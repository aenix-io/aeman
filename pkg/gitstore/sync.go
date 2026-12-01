package gitstore

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/format/packfile"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/protocol/packp"
	"github.com/go-git/go-git/v5/plumbing/protocol/packp/capability"
	"github.com/go-git/go-git/v5/plumbing/protocol/packp/sideband"
	"github.com/go-git/go-git/v5/plumbing/transport"
	"github.com/go-git/go-git/v5/plumbing/transport/client"
	"github.com/go-git/go-git/v5/storage"
)

// Sync is how a domain's clone talks to its remote: clone (shallow), fetch
// what others pushed, push what we committed, deepen the history to a time
// horizon, and tidy the object store. Nothing here touches the branch on
// its own except Clone and ResetTo: fetch reports the remote tip, the caller
// re-applies its queue and adopts it.
//
// Fetch and deepen drive one upload-pack session by hand rather than going
// through go-git's Fetch: that one has no time-based depth, applies only
// the server's "shallow" lines and not its "unshallow" lines, and offers
// every local ref as a "have" — including commits the remote has never seen,
// which a strict server refuses. Here the only have is the tip the remote
// is known to hold.

// Remote is where a domain's repository lives: a URL and how to
// authenticate. Nothing forge-specific — HTTPS with a token works the same
// on GitHub, GitLab, Gitea and a bare repository on a server.
type Remote struct {
	URL  string
	Auth transport.AuthMethod
}

const remoteName = "origin"

// ErrStoreLost is returned when the directory of an on-disk store was
// removed while the Repo was in use. Its refs and shallow list went with
// it: a fetch would ask the remote for the whole history and a commit
// would start a new root, so both are refused.
var ErrStoreLost = errors.New("gitstore: the on-disk store was removed while in use")

// ErrNoRemoteTip is returned when the remote has no branch to sync with.
var ErrNoRemoteTip = errors.New("gitstore: remote has no such branch")

// Clone clones the remote's branch into s. depth 1 is the board's current
// state — the cold start; 0 is the whole history.
func Clone(ctx context.Context, s storage.Storer, remote Remote, opts Options, depth int) (*Repo, error) {
	r := wrap(s, opts)
	_, err := git.CloneContext(ctx, s, nil, &git.CloneOptions{
		URL:           remote.URL,
		Auth:          remote.Auth,
		RemoteName:    remoteName,
		ReferenceName: r.branch,
		SingleBranch:  true,
		NoCheckout:    true,
		Depth:         depth,
	})
	if err != nil {
		// An unborn remote, or one with commits on other branches but no
		// board branch: for the board both are "not initialised".
		var noRef git.NoMatchingRefSpecError
		if errors.Is(err, transport.ErrEmptyRemoteRepository) || errors.As(err, &noRef) {
			return nil, fmt.Errorf("%w: %s", ErrEmptyRepository, remote.URL)
		}
		return nil, fmt.Errorf("gitstore: clone %s: %w", remote.URL, err)
	}
	r.token = r.claimStore()
	return r, nil
}

// tracking is the remote-tracking ref for the board branch.
func (r *Repo) tracking() plumbing.ReferenceName {
	return plumbing.NewRemoteReferenceName(remoteName, r.branch.Short())
}

// RemoteTip is the last known tip of the remote's branch (zero if never
// fetched or pushed).
func (r *Repo) RemoteTip() plumbing.Hash {
	ref, err := r.st().Reference(r.tracking())
	if err != nil {
		return plumbing.ZeroHash
	}
	return ref.Hash()
}

// Fetch brings the remote's branch into the tracking ref — no depth, so a
// shallow clone gains no new boundaries — and reports the remote tip and
// whether it moved since the last fetch or push. The local branch is not
// touched.
func (r *Repo) Fetch(ctx context.Context, remote Remote) (plumbing.Hash, bool, error) {
	gen := r.gen.Load()
	before := r.RemoteTip()
	tip, err := r.uploadPack(ctx, remote, func(req *packp.UploadPackRequest, tip plumbing.Hash) bool {
		if tip == before {
			return false // nothing new
		}
		if !before.IsZero() && r.has(before) {
			req.Haves = []plumbing.Hash{before}
		}
		return true
	})
	if err != nil {
		return plumbing.ZeroHash, false, fmt.Errorf("gitstore: fetch: %w", err)
	}
	if tip != before {
		if err := r.setFetchedTip(tip, gen); err != nil {
			return plumbing.ZeroHash, false, err
		}
	}
	return tip, tip != before, nil
}

// setFetchedTip records a fetched tip, unless the store the fetch ran on was
// replaced meanwhile (see markPushed): the pack went to the old storer, and
// the new store would name a tip it does not hold.
func (r *Repo) setFetchedTip(tip plumbing.Hash, gen uint64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.sameStore(gen); err != nil {
		return fmt.Errorf("gitstore: fetch: %w", err)
	}
	return r.st().SetReference(plumbing.NewHashReference(r.tracking(), tip))
}

// sameStore refuses a write for an operation that started on generation gen
// once the store was adopted away or its directory holds another clone: the
// old storer reads and writes at the same path. Under mu or packMu.
func (r *Repo) sameStore(gen uint64) error {
	if r.gen.Load() != gen || r.replacedOnDisk() {
		return fmt.Errorf("%w: %s", ErrStoreLost, r.dir)
	}
	return nil
}

// DeepenSince fetches, into a shallow clone, every commit of the remote's
// branch newer than since, and repairs the shallow list: (old + shallows −
// unshallows). One round-trip, exact to the day.
func (r *Repo) DeepenSince(ctx context.Context, remote Remote, since time.Time) error {
	_, err := r.uploadPack(ctx, remote, func(req *packp.UploadPackRequest, _ plumbing.Hash) bool {
		req.Depth = packp.DepthSince(since)
		if h := r.RemoteTip(); !h.IsZero() && r.has(h) {
			req.Haves = append(req.Haves, h)
		}
		return true
	})
	// Nothing newer than since to send — go-git's own fetch reads this as
	// up to date too.
	if err != nil && !errors.Is(err, transport.ErrEmptyUploadPackRequest) {
		return fmt.Errorf("gitstore: deepen: %w", err)
	}
	return nil
}

// uploadPack runs one upload-pack session for the board branch: advertise,
// let build shape the request (haves, depth) — build returns false to skip
// the transfer — store the pack, apply shallow and unshallow lines. It
// returns the remote's tip.
func (r *Repo) uploadPack(ctx context.Context, remote Remote, build func(*packp.UploadPackRequest, plumbing.Hash) bool) (tip plumbing.Hash, err error) {
	gen := r.gen.Load()
	if err := r.CheckStore(); err != nil {
		return plumbing.ZeroHash, err
	}
	ep, err := transport.NewEndpoint(remote.URL)
	if err != nil {
		return plumbing.ZeroHash, err
	}
	cl, err := client.NewClient(ep)
	if err != nil {
		return plumbing.ZeroHash, err
	}
	sess, err := cl.NewUploadPackSession(ep, remote.Auth)
	if err != nil {
		return plumbing.ZeroHash, err
	}
	defer closeKeep(sess, &err)
	ar, err := sess.AdvertisedReferencesContext(ctx)
	if err != nil {
		return plumbing.ZeroHash, err
	}
	refs, err := ar.AllReferences()
	if err != nil {
		return plumbing.ZeroHash, err
	}
	ref, ok := refs[r.branch]
	if !ok {
		return plumbing.ZeroHash, ErrNoRemoteTip
	}
	tip = ref.Hash()
	req := packp.NewUploadPackRequestFromCapabilities(ar.Capabilities)
	req.Wants = []plumbing.Hash{tip}
	if !build(req, tip) {
		return tip, nil
	}
	if !req.Depth.IsZero() && !ar.Capabilities.Supports(capability.DeepenSince) {
		return plumbing.ZeroHash, errors.New("remote does not support deepen-since")
	}
	for _, cp := range []capability.Capability{capability.Shallow, capability.DeepenSince, capability.OFSDelta, capability.Sideband64k, capability.NoProgress} {
		if ar.Capabilities.Supports(cp) {
			if err := req.Capabilities.Set(cp); err != nil {
				return plumbing.ZeroHash, err
			}
		}
	}
	shallows, err := r.st().Shallow()
	if err != nil {
		return plumbing.ZeroHash, err
	}
	if len(shallows) > 0 {
		if !ar.Capabilities.Supports(capability.Shallow) {
			return plumbing.ZeroHash, errors.New("remote does not support shallow clients")
		}
		req.Shallows = shallows
	}
	resp, err := sess.UploadPack(ctx, req)
	if err != nil {
		return plumbing.ZeroHash, err
	}
	defer closeKeep(resp, &err)
	var body io.Reader = resp
	if req.Capabilities.Supports(capability.Sideband64k) {
		body = sideband.NewDemuxer(sideband.Sideband64k, resp)
	}
	// One hold of packMu: Adopt swaps the store under it. The directory can
	// still be cloned again during the transfer, so the shallow list is
	// checked against the store as well as the pack.
	r.packMu.Lock()
	defer r.packMu.Unlock()
	if err := r.sameStore(gen); err != nil {
		return plumbing.ZeroHash, err
	}
	if err := r.storePackLocked(body, gen); err != nil {
		return plumbing.ZeroHash, err
	}
	if len(resp.Shallows) > 0 || len(resp.Unshallows) > 0 {
		if err := r.applyShallows(gen, resp.Shallows, resp.Unshallows); err != nil {
			return plumbing.ZeroHash, err
		}
	}
	return tip, nil
}

// SetStoreGuard adds a check CheckStore runs first: a store lost in a way
// HEAD cannot show — its directory removed and refilled by another process —
// is known only to the Repo's owner. A non-nil error from guard refuses
// commit, fetch and deepen with that error. Call it before the Repo is
// shared between goroutines.
func (r *Repo) SetStoreGuard(guard func() error) { r.guard = guard }

// CheckStore reports the guard's error first, if a guard is set and fails
// (see SetStoreGuard), then ErrStoreLost when the on-disk store is gone. HEAD
// is the witness: go-git writes it only when the store is created, so neither
// a fetch nor a commit into the emptied directory brings it back.
func (r *Repo) CheckStore() error {
	if r.guard != nil {
		if err := r.guard(); err != nil {
			return err
		}
	}
	if r.dir == "" {
		return nil
	}
	if _, err := os.Stat(filepath.Join(r.dir, "HEAD")); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("%w: %s", ErrStoreLost, r.dir)
		}
		return err
	}
	return nil
}

// storePack writes a received pack into the store. go-git leaves its
// temporary pack file behind when the pack does not parse — a transfer cut
// short by the deadline — so a failed write removes every temporary pack.
// packMu makes that safe: it also holds off Maintain, whose git repack
// writes its own tmp_pack_*, and the data-directory lock keeps other
// processes out. go-git leaves the file open on that path, so its space is
// returned only once the garbage collector closes the descriptors.
func (r *Repo) storePack(body io.Reader) error {
	r.packMu.Lock()
	defer r.packMu.Unlock()
	return r.storePackLocked(body, r.gen.Load())
}

// storePackLocked is storePack under packMu for a transfer that started on
// generation gen. A store replaced meanwhile skips the cleanup: the pack
// directory is then the fresh clone's, and its temporary packs are its own.
func (r *Repo) storePackLocked(body io.Reader, gen uint64) error {
	err := packfile.UpdateObjectStorage(r.st(), body)
	if err == nil || r.dir == "" || r.sameStore(gen) != nil {
		return err
	}
	// Not filepath.Glob: dir may hold its metacharacters.
	packs := filepath.Join(r.dir, "objects", "pack")
	entries, _ := os.ReadDir(packs)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "tmp_pack_") {
			_ = os.Remove(filepath.Join(packs, e.Name()))
		}
	}
	return err
}

// has reports whether the object is in the local store.
func (r *Repo) has(h plumbing.Hash) bool {
	_, err := r.st().EncodedObject(plumbing.AnyObject, h)
	return err == nil
}

// Push sends the local branch to the remote. Any error may be a rejected
// non-fast-forward — a shallow clone reports it as "object not found" — so
// the caller does not classify: it fetches, and if the remote moved it
// re-applies and retries. On success the tracking ref is the pushed tip.
func (r *Repo) Push(ctx context.Context, remote Remote) error {
	return r.push(ctx, remote, false)
}

// PushForce writes the local branch over the remote's whatever it holds —
// a migration re-run with --force replaces the earlier import and anything
// written since. Nothing on the request path uses it: a rejected push there
// is re-applied on the remote's tip (Rebase), never forced.
func (r *Repo) PushForce(ctx context.Context, remote Remote) error {
	return r.push(ctx, remote, true)
}

func (r *Repo) push(ctx context.Context, remote Remote, force bool) error {
	gen := r.gen.Load()
	head := r.Head()
	if head.IsZero() {
		return errors.New("gitstore: nothing to push")
	}
	spec := r.branch.String() + ":" + r.branch.String()
	if force {
		spec = "+" + spec
	}
	rem := git.NewRemote(r.st(), &config.RemoteConfig{Name: remoteName, URLs: []string{remote.URL}})
	err := rem.PushContext(ctx, &git.PushOptions{
		Auth:     remote.Auth,
		RefSpecs: []config.RefSpec{config.RefSpec(spec)},
	})
	if err != nil && !errors.Is(err, git.NoErrAlreadyUpToDate) {
		return fmt.Errorf("gitstore: push: %w", err)
	}
	return r.markPushed(head, gen)
}

// PushGit sends the branch through the system `git` binary and, on success,
// marks it pushed (the tracking ref, as the go-git path does). go-git's own
// PushContext walks the whole object graph to negotiate and on a real board —
// a shallow clone that has still accumulated a hundred thousand objects — that
// takes longer than any deadline the sync can give it, so the board's commits
// never leave; system git does the same push in a couple of seconds. The
// credential is handed to git through an inline helper that reads it from the
// environment, so the token is never in the process's argv (where the process
// list would expose it); an empty password means no credential, for a public
// or on-disk remote. `git push` is fast-forward by default, so a diverged
// remote is rejected, not overwritten — the caller fetches and re-applies, as
// with the go-git path.
func (r *Repo) PushGit(ctx context.Context, url, username, password string) error {
	gen := r.gen.Load()
	head := r.Head()
	if head.IsZero() {
		return errors.New("gitstore: nothing to push")
	}
	if r.dir == "" {
		return errors.New("gitstore: PushGit needs an on-disk repository")
	}
	spec := r.branch.String() + ":" + r.branch.String()
	args := []string{"-c", "safe.directory=*"}
	env := os.Environ()
	if password != "" {
		args = append(args, "-c", `credential.helper=!f() { echo "username=$AEMAN_GIT_USER"; echo "password=$AEMAN_GIT_PASS"; }; f`)
		env = append(env, "AEMAN_GIT_USER="+username, "AEMAN_GIT_PASS="+password)
	}
	args = append(args, "-C", r.dir, "push", url, spec)
	//nolint:gosec // git is a fixed binary, url and dir are the server's own, and the token rides the environment rather than argv
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Env = env
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("gitstore: push: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return r.markPushed(head, gen)
}

// ResetTo moves the local branch to a commit — onto a freshly fetched
// remote tip before the queue is re-applied on top of it.
func (r *Repo) ResetTo(h plumbing.Hash) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.resetLocked(h); err != nil {
		return err
	}
	_ = r.syncJournalHeld(h)
	return nil
}

// markPushed moves the tracking ref to what the remote now holds; the
// journal loses what the push delivered.
func (r *Repo) markPushed(head plumbing.Hash, gen uint64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	// Pushed from a store Adopt has since replaced: the new one may not hold
	// head, and learns the remote's tip from its own fetch.
	if r.sameStore(gen) != nil {
		return nil
	}
	if err := r.st().SetReference(plumbing.NewHashReference(r.tracking(), head)); err != nil {
		return err
	}
	_ = r.syncJournalHeld(r.Head())
	return nil
}

func (r *Repo) resetLocked(h plumbing.Hash) error {
	return r.st().SetReference(plumbing.NewHashReference(r.branch, h))
}

// Unpushed counts the local commits the remote has not seen: from the tip
// back to the last known remote tip (within the loaded history).
func (r *Repo) Unpushed() (int, error) {
	cs, err := r.UnpushedCommits()
	return len(cs), err
}

// ChangedPaths lists the paths whose content differs between two commits'
// trees, sorted. A remote commit's diff goes through ParsePath from here.
func (r *Repo) ChangedPaths(from, to plumbing.Hash) ([]string, error) {
	fromTree, err := r.treeOf(from)
	if err != nil {
		return nil, err
	}
	toTree, err := r.treeOf(to)
	if err != nil {
		return nil, err
	}
	changes, err := object.DiffTree(fromTree, toTree)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var out []string
	for _, ch := range changes {
		name := ch.To.Name
		if name == "" {
			name = ch.From.Name
		}
		if !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out, nil
}

// treeOf returns a commit's tree, or nil for the zero hash.
func (r *Repo) treeOf(h plumbing.Hash) (*object.Tree, error) {
	if h.IsZero() {
		return nil, nil //nolint:nilnil // nil tree is "nothing", the diff handles it
	}
	c, err := object.GetCommit(r.st(), h)
	if err != nil {
		return nil, err
	}
	return c.Tree()
}

// applyShallows sets the shallow list to old + added − removed, for a
// transfer that started on generation gen. Under packMu.
func (r *Repo) applyShallows(gen uint64, added, removed []plumbing.Hash) error {
	if err := r.sameStore(gen); err != nil {
		return err
	}
	old, err := r.st().Shallow()
	if err != nil {
		return err
	}
	drop := map[plumbing.Hash]bool{}
	for _, h := range removed {
		drop[h] = true
	}
	seen := map[plumbing.Hash]bool{}
	next := []plumbing.Hash{}
	for _, h := range append(old, added...) {
		if drop[h] || seen[h] {
			continue
		}
		seen[h] = true
		next = append(next, h)
	}
	return r.st().SetShallow(next)
}

func closeKeep(c io.Closer, err *error) {
	if cerr := c.Close(); cerr != nil && *err == nil {
		*err = cerr
	}
}

// Maintain packs the store's loose objects and packs into one pack. go-git
// never packs on its own — a commit leaves ~4 loose objects and every fetch
// writes its own pack — and its own RepackObjects OVERFLOWS THE STACK on a
// real history rather than packing it, so the store grew without bound until
// a push could not be built inside its deadline. The board's clone is a plain
// on-disk git repository, so this shells out to the system `git`, which packs
// it in one pass. A store with no on-disk path (an in-memory one, or a caller
// that set no Dir) is left alone.
func (r *Repo) Maintain(ctx context.Context) error {
	if r.dir == "" {
		return nil
	}
	// git's repack output is named tmp_pack_* as well; see storePack.
	r.packMu.Lock()
	defer r.packMu.Unlock()
	// -a -d packs everything into a single pack and drops the loose objects
	// and packs it made redundant. safe.directory keeps git from refusing a
	// repository whose owner it cannot vouch for — go-git made this clone and
	// we run as its owner, so the check has nothing to add.
	//nolint:gosec // git is a fixed binary and r.dir is the server's own data path, never user input
	cmd := exec.CommandContext(ctx, "git", "-c", "safe.directory=*", "-C", r.dir, "repack", "-a", "-d")
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("gitstore: repack: %w: %s", err, strings.TrimSpace(string(out)))
	}
	// git rewrote the packs and DELETED the ones it replaced. The storer's
	// pack index is a map built once and cached for the life of the process,
	// so every object that lived in a deleted pack would read as missing —
	// the board loads zero cards and every push fails the same way, while the
	// repository on disk is perfectly healthy — until a restart built a fresh
	// storer. Rebuilding the index here is what makes it safe to run live.
	if rs, ok := r.st().(interface{ Reindex() }); ok {
		rs.Reindex()
	}
	return nil
}
