package gitstore

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/storage"
)

// One action, one commit. An action is what an HTTP request or MCP call did
// — Carry Over over twelve cards, a rename, a slider's final value — and the
// commit it becomes touches every file it changed, names the actor as author,
// the server as committer, and carries the machine-readable trailers the
// activity log is read from. Everything goes through the object store —
// blob, the trees along each path, commit — never through a worktree.

// Identity is a name/email pair for author or committer.
type Identity struct {
	Name  string
	Email string
}

// Options configures a Repo.
type Options struct {
	// Committer is the server's identity; it is also the author of
	// unattributed actions (the sweep, an import).
	Committer Identity
	// AuthorEmail renders an actor's login as an email; nil gives
	// <login>@aeman.
	AuthorEmail func(login string) string
	// Branch is the ref commits land on; empty means refs/heads/main.
	Branch plumbing.ReferenceName
	// Dir is the on-disk path of a filesystem-backed store. It lets
	// Maintain repack through the system `git` binary, which go-git's own
	// RepackObjects cannot do without overflowing the stack on a real
	// history. Empty (an in-memory store, or a caller that did not set it)
	// makes Maintain a no-op.
	Dir string
	// Journal is the file that keeps the unpushed commits outside the
	// clone (journal.go); empty keeps none. It belongs outside the clone's
	// directory, somewhere the system does not clean.
	Journal string
	// JournalMax is the size past which Commit is refused while the journal
	// waits for a push; zero means DefaultJournalMax.
	JournalMax int64
}

// Repo is one domain's repository: a go-git object store and the branch the
// board lives on. Writes are serialised — one writer per repository.
type Repo struct {
	// sv is the object store, swapped whole by Adopt when the clone is
	// made again; read it through st.
	sv atomic.Pointer[storerRef]
	// gen counts the stores Adopt took in: a push names the store it was
	// made from by it.
	gen atomic.Uint64
	// token is what storeTokenFile held when this store was opened; a clone
	// made again into dir writes another. Under mu.
	token  string
	opts   Options
	branch plumbing.ReferenceName
	dir    string // on-disk path for `git repack`; empty = no repack
	mu     sync.Mutex
	packMu sync.Mutex
	guard  func() error // see SetStoreGuard
	// idx is the per-path history (see pathIndex), built on the first log
	// read and kept in step with the head; idxMu guards it apart from mu,
	// so a log read never waits on a commit and vice versa.
	idxMu sync.Mutex
	idx   *pathIndex
	// snapMu guards the snapshot memo: the board as it reads at ONE commit.
	// A commit is immutable, so the same hash always yields the same board —
	// and a single request re-reads the whole tree once per field it writes
	// otherwise (every setter takes a snapshot to decide where the card
	// belongs), which is why a carry-over over a 2400-card board took
	// minutes rather than the second it spends writing.
	snapMu   sync.Mutex
	snapHead plumbing.Hash
	snap     *Snapshot
	// asOfMu guards the moments already resolved to a commit (asOfSeen),
	// under the head they were resolved at. Finding "the newest commit at or
	// before this evening" walks back from the head one commit at a time, so
	// an old day costs the whole history — and a person stepping back through
	// the days pays it again on every step. A moment already answered is the
	// place the next walk STARTS from: the answer for a later moment is an
	// ancestor of the head and no newer than the day being asked for, so the
	// walk from it is the same walk, minus the part already done.
	asOfMu      sync.Mutex
	asOfHead    plumbing.Hash
	asOfHorizon string
	asOfSeen    []resolvedAt
	// journalMu guards the journal file and what is known about it; it is
	// taken after mu, never before.
	journalMu   sync.Mutex
	journalSize int64
	journalErr  error
	// journalTaken: this store has taken the journal in — there was none
	// when it was opened, or ReplayJournal ran on it. Until then the
	// journal may hold commits the store lacks, and is left alone.
	journalTaken bool
}

// snapshotAt returns the memoized snapshot for a tip, if that is the tip it
// was read at. The copy is the caller's: LoadAll stamps every entry with
// its domain's name, and a caller that wrote through to the memo would
// hand the next reader a board stamped for somebody else.
func (r *Repo) snapshotAt(head plumbing.Hash) (Snapshot, bool) {
	r.snapMu.Lock()
	defer r.snapMu.Unlock()
	if r.snap == nil || r.snapHead != head {
		return Snapshot{}, false
	}
	return r.snap.clone(), true
}

// rememberSnapshot memoizes one tip's snapshot, replacing whatever tip was
// remembered before: the board moves forward, and a reader of an older tip
// is a log read, which has its own path.
func (r *Repo) rememberSnapshot(head plumbing.Hash, s Snapshot) {
	r.snapMu.Lock()
	defer r.snapMu.Unlock()
	kept := s.clone()
	r.snapHead, r.snap = head, &kept
}

// Action is what one commit records.
type Action struct {
	// Name is the action kind — today's event kinds plus the actions that
	// never had one (carry-over, rename-scope, import, sweep, …).
	Name string
	// ID ties the commits of one action together across domains; empty
	// for single-domain actions that need no correlation. Commit mints one
	// when a journal is enabled and none was supplied.
	ID string
	// Actor is the login; empty means the server acted on its own.
	Actor string
	// Summary is the human first line of the message.
	Summary string
	// At is the action time — the commit date. Zero means now.
	At time.Time
	// Cards are the ids the action touched.
	Cards []string
	// Changes carry payloads that are not field diffs.
	Changes []Change
	// Trailers are extra "Aeman-Key: value" lines a caller adds — the
	// migration marks its reconcile commit this way. Keys are written
	// verbatim and must start with "Aeman-".
	Trailers map[string]string
	// Group names one run of a write group (Aeman-Group); a rerun of the
	// same group carries the same id. Empty for a write with no group.
	Group string
	// RerunSince marks a group run again after its store was lost: a
	// repository whose history has a commit of this Group from RerunSince
	// on took its share before the loss — kept, or brought back by the
	// journal — and takes no second one, which would repeat a delta like an
	// appended note. Zero for a first run.
	RerunSince time.Time
	// AllowEmpty makes a commit even when no file changed: an annotation —
	// the migration records an event whose payload is not a field. Live
	// actions never set it; a no-op stays a no-op.
	AllowEmpty bool
}

// Change is one Aeman-Change trailer: a change on a card whose from/to
// cannot be read from the file's diff.
type Change struct {
	Card string
	Kind string
	From string
	To   string
}

// FileWrite is one file's new content; nil Data deletes the file.
type FileWrite struct {
	Path string
	Data []byte
}

// Init creates the repository in an empty storer.
func Init(s storage.Storer, opts Options) (*Repo, error) {
	if _, err := git.Init(s, nil); err != nil {
		return nil, fmt.Errorf("gitstore: init: %w", err)
	}
	r := wrap(s, opts)
	if err := s.SetReference(plumbing.NewSymbolicReference(plumbing.HEAD, r.branch)); err != nil {
		return nil, err
	}
	r.token = r.claimStore()
	return r, nil
}

// Open wraps an existing repository.
func Open(s storage.Storer, opts Options) *Repo {
	return wrap(s, opts)
}

var defaultBranch = plumbing.NewBranchReferenceName("main")

func wrap(s storage.Storer, opts Options) *Repo {
	if opts.Branch == "" {
		opts.Branch = defaultBranch
	}
	if opts.AuthorEmail == nil {
		opts.AuthorEmail = func(login string) string { return login + "@aeman" }
	}
	r := &Repo{opts: opts, branch: opts.Branch, dir: opts.Dir}
	r.sv.Store(&storerRef{s})
	r.journalTaken = !journalExists(opts.Journal)
	r.token = r.claimStore()
	return r
}

// storeTokenFile names one store in its directory. Not the HEAD file's
// identity: ext4 hands a removed file's inode to the next one created.
const storeTokenFile = "aeman-store"

// claimStore reads the directory's store token, writing a fresh one into a
// store that has none; "" when there is no on-disk store yet.
func (r *Repo) claimStore() string {
	if r.dir == "" {
		return ""
	}
	if _, err := os.Stat(filepath.Join(r.dir, "HEAD")); err != nil {
		return ""
	}
	path := filepath.Join(r.dir, storeTokenFile)
	if b, err := os.ReadFile(path); err == nil && len(b) > 0 { //nolint:gosec // the store's own directory
		return string(b)
	}
	token := NewID(time.Now())
	if err := os.WriteFile(path, []byte(token), 0o600); err != nil {
		return ""
	}
	return token
}

// replacedOnDisk says dir no longer holds this store: removed, or a clone
// made again there, which the old storer's writes would land in. Under mu or
// packMu, both of which Adopt holds while it swaps the token.
func (r *Repo) replacedOnDisk() bool {
	if r.token == "" {
		return false
	}
	b, err := os.ReadFile(filepath.Join(r.dir, storeTokenFile)) //nolint:gosec // the store's own directory
	return err != nil || string(b) != r.token
}

// resolvedAt is a moment answered: the newest commit made at or before it,
// and whether the history reaches back that far at all.
type resolvedAt struct {
	at   time.Time
	hash plumbing.Hash
	ok   bool
}

// asOfStart is where a walk for `at` should begin, and the answer itself when
// it is already known. The head is the fallback.
func (r *Repo) asOfStart(at time.Time, head plumbing.Hash, horizon string) (start plumbing.Hash, known *resolvedAt) {
	r.asOfMu.Lock()
	defer r.asOfMu.Unlock()
	// The HORIZON is part of the answer as much as the head is: a deepen
	// makes days readable that were refused a moment ago, and a memo that
	// forgot it answered a day the clone did not hold with the day beside it.
	if r.asOfHead != head || r.asOfHorizon != horizon {
		r.asOfHead, r.asOfHorizon, r.asOfSeen = head, horizon, nil
	}
	start = head
	var best *resolvedAt
	for i := range r.asOfSeen {
		e := &r.asOfSeen[i]
		if e.at.Equal(at) {
			return start, e
		}
		// The closest moment ABOVE the one asked for: its commit is at or
		// before it, so nothing between it and here can be newer than `at`.
		if e.ok && !e.at.Before(at) && (best == nil || e.at.Before(best.at)) {
			best = e
		}
	}
	if best == nil {
		return start, nil
	}
	// "The board had not begun" is remembered as ok with a ZERO hash, and it
	// ANSWERS every earlier moment: no commit at or before that one means
	// none at or before this one either. It is not a place to walk from —
	// taken for one, the walk opened a zero hash and got "object not found",
	// which is how a day before a board's first commit answered 502 (and
	// LoadAsOfDay poisoned itself with it inside a single request: it reads
	// the day's own tree first, then asks for the day before).
	if best.hash.IsZero() {
		return start, best
	}
	start = best.hash
	return start, nil
}

// asOfResolved remembers a moment's answer, keeping the memo small.
func (r *Repo) asOfResolved(at time.Time, head plumbing.Hash, horizon string, h plumbing.Hash, ok bool) {
	r.asOfMu.Lock()
	defer r.asOfMu.Unlock()
	if r.asOfHead != head || r.asOfHorizon != horizon {
		return // it moved under us: the answer is not ours to keep
	}
	const keep = 32
	if len(r.asOfSeen) >= keep {
		r.asOfSeen = r.asOfSeen[1:]
	}
	r.asOfSeen = append(r.asOfSeen, resolvedAt{at: at, hash: h, ok: ok})
}

// Storer exposes the underlying object store (for sync and tests).
func (r *Repo) Storer() storage.Storer { return r.st() }

type storerRef struct{ storage.Storer }

func (r *Repo) st() storage.Storer { return r.sv.Load().Storer }

// Adopt takes over another Repo's object store — a clone made again into the
// directory this one's store lost — so every holder of this Repo keeps using
// it. Both must be the same branch and directory. The memos built over the
// old store are dropped: the new one may be shallower and holds none of the
// old commits the remote never saw. A read already walking the old store —
// one that does not hold the writers' lock — may fail once; the next one
// reads the new store.
func (r *Repo) Adopt(fresh *Repo) error {
	if fresh.branch != r.branch || fresh.dir != r.dir {
		return fmt.Errorf("gitstore: adopt %s at %q into %s at %q: not the same store", fresh.branch, fresh.dir, r.branch, r.dir)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.packMu.Lock()
	r.sv.Store(fresh.sv.Load())
	r.gen.Add(1)
	r.token = fresh.token
	r.packMu.Unlock()
	r.idxMu.Lock()
	r.idx = nil
	r.idxMu.Unlock()
	r.snapMu.Lock()
	r.snapHead, r.snap = plumbing.ZeroHash, nil
	r.snapMu.Unlock()
	r.asOfMu.Lock()
	r.asOfHead, r.asOfHorizon, r.asOfSeen = plumbing.ZeroHash, "", nil
	r.asOfMu.Unlock()
	r.journalMu.Lock()
	r.journalTaken = !journalExists(r.opts.Journal)
	r.journalMu.Unlock()
	return nil
}

// Dir is the on-disk path of a filesystem-backed store, empty for an
// in-memory one. A caller pushes through the system git only when it is set.
func (r *Repo) Dir() string { return r.dir }

// Branch is the ref the board lives on.
func (r *Repo) Branch() plumbing.ReferenceName { return r.branch }

// Head is the branch tip, or the zero hash when the branch is unborn.
func (r *Repo) Head() plumbing.Hash {
	ref, err := r.st().Reference(r.branch)
	if err != nil {
		return plumbing.ZeroHash
	}
	return ref.Hash()
}

// CommitObject reads a commit.
func (r *Repo) CommitObject(h plumbing.Hash) (*object.Commit, error) {
	return object.GetCommit(r.st(), h)
}

// Commit applies the writes on top of the branch tip and records them as
// one commit. It returns the zero hash — and makes no commit — when the
// writes change nothing: the same bytes again, or a delete of a file that
// is not there.
func (r *Repo) Commit(a Action, writes []FileWrite) (plumbing.Hash, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	when := a.At
	if when.IsZero() {
		when = time.Now()
	}
	if a.ID == "" && r.opts.Journal != "" {
		a.ID = NewID(when)
	}
	committer := object.Signature{Name: r.opts.Committer.Name, Email: r.opts.Committer.Email, When: when}
	author := committer
	if a.Actor != "" {
		author = object.Signature{Name: a.Actor, Email: r.opts.AuthorEmail(a.Actor), When: when}
	}
	if err := r.journalRefuses(); err != nil {
		return plumbing.ZeroHash, err
	}
	return r.commitLocked(a.message(), author, committer, writes, a.AllowEmpty, true)
}

// commitLocked is Commit with the lock held and the message and signatures
// already decided — what a replay uses to record a commit again verbatim.
// journal writes the journal with the new commit in it before the branch
// moves (journal.go); a replay passes false and writes it once at its end.
func (r *Repo) commitLocked(msg string, author, committer object.Signature, writes []FileWrite, allowEmpty, journal bool) (plumbing.Hash, error) {
	if err := r.CheckStore(); err != nil {
		return plumbing.ZeroHash, err
	}
	head := r.Head()
	root, err := r.loadRoot(head)
	if err != nil {
		return plumbing.ZeroHash, err
	}
	changed := false
	for _, w := range writes {
		ch, err := r.apply(root, w)
		if err != nil {
			return plumbing.ZeroHash, err
		}
		changed = changed || ch
	}
	if !changed && !allowEmpty {
		return plumbing.ZeroHash, nil
	}
	treeHash, err := r.writeTree(root)
	if err != nil {
		return plumbing.ZeroHash, err
	}
	if !changed && head.IsZero() {
		return plumbing.ZeroHash, errors.New("gitstore: an empty commit needs a parent")
	}
	c := &object.Commit{
		Author:    author,
		Committer: committer,
		Message:   msg,
		TreeHash:  treeHash,
	}
	if !head.IsZero() {
		c.ParentHashes = []plumbing.Hash{head}
	}
	o := r.st().NewEncodedObject()
	if err := c.Encode(o); err != nil {
		return plumbing.ZeroHash, err
	}
	h, err := r.st().SetEncodedObject(o)
	if err != nil {
		return plumbing.ZeroHash, err
	}
	if journal {
		if err := r.syncJournalHeld(h); err != nil {
			return plumbing.ZeroHash, err
		}
	}
	if err := r.st().SetReference(plumbing.NewHashReference(r.branch, h)); err != nil {
		if journal {
			// The journal should not keep a commit the caller is told
			// failed; if this rewrite fails too, it does, and a replay
			// gives the write after all.
			_ = r.syncJournalHeld(head)
		}
		return plumbing.ZeroHash, err
	}
	return h, nil
}

// message renders the summary and the trailer block.
//
// Every interpolated value passes through oneLine first. The trailer block IS
// the activity log (it is what ParseTrailers reads back), so a value a caller
// controls — a date, a title, a login, an id — must not be able to carry a
// newline and open a forged `Aeman-` line of its own. Without this a date
// like "2026-01-01\nAeman-Change: <victim> done - -\nAeman-Actor: lead" wrote
// a done event on another card, attributed to someone else. Field validation
// (dates, ids) is the first line; this is the one at the sink, past which
// nothing reaches the message unescaped.
func (a Action) message() string {
	var b strings.Builder
	b.WriteString(oneLine(a.Summary))
	b.WriteString("\n\nAeman-Action: " + oneLine(a.Name) + "\n")
	if a.ID != "" {
		b.WriteString("Aeman-Action-Id: " + oneLine(a.ID) + "\n")
	}
	if a.Group != "" {
		b.WriteString("Aeman-Group: " + oneLine(a.Group) + "\n")
	}
	if a.Actor != "" {
		b.WriteString("Aeman-Actor: " + oneLine(a.Actor) + "\n")
	}
	if len(a.Cards) > 0 {
		cards := make([]string, len(a.Cards))
		for i, c := range a.Cards {
			cards[i] = oneLine(c)
		}
		b.WriteString("Aeman-Cards: " + strings.Join(cards, " ") + "\n")
	}
	for _, ch := range a.Changes {
		b.WriteString("Aeman-Change: " + oneLine(ch.Card) + " " + oneLine(ch.Kind) + " " + oneLine(dash(ch.From)) + " " + oneLine(dash(ch.To)) + "\n")
	}
	keys := make([]string, 0, len(a.Trailers))
	for k := range a.Trailers {
		keys = append(keys, k)
	}
	sort.Strings(keys) // a stable order keeps identical actions byte-identical
	for _, k := range keys {
		b.WriteString(oneLine(k) + ": " + oneLine(a.Trailers[k]) + "\n")
	}
	return b.String()
}

// oneLine flattens CR and LF to a space so a trailer value cannot break out of
// its line. A trailer is one line by construction; a legitimate value never
// carries a newline, so collapsing one is lossless for real data and closes
// the injection for hostile data.
var trailerNewlines = strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ")

func oneLine(s string) string { return trailerNewlines.Replace(s) }

func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// Trailers is the machine-readable part of a commit message.
type Trailers struct {
	Action   string
	ActionID string
	Group    string
	Actor    string
	Cards    []string
	Changes  []Change
	// Extra holds the Aeman-* keys this package does not interpret
	// (Aeman-Moved-From, Aeman-Migration, …); nil when there are none.
	Extra map[string]string
}

// ParseTrailers reads the Aeman-* trailer block: the run of trailer lines
// at the end of the message. Anything before it is prose and is ignored.
func ParseTrailers(msg string) Trailers {
	lines := strings.Split(strings.TrimRight(msg, "\n"), "\n")
	var tr Trailers
	start := len(lines)
	for start > 0 && strings.HasPrefix(lines[start-1], "Aeman-") && strings.Contains(lines[start-1], ": ") {
		start--
	}
	for _, line := range lines[start:] {
		key, val, _ := strings.Cut(line, ": ")
		switch key {
		case "Aeman-Action":
			tr.Action = val
		case "Aeman-Action-Id":
			tr.ActionID = val
		case "Aeman-Group":
			tr.Group = val
		case "Aeman-Actor":
			tr.Actor = val
		case "Aeman-Cards":
			tr.Cards = strings.Fields(val)
		case "Aeman-Change":
			f := strings.Fields(val)
			if len(f) == 4 {
				tr.Changes = append(tr.Changes, Change{Card: f[0], Kind: f[1], From: undash(f[2]), To: undash(f[3])})
			}
		default:
			if tr.Extra == nil {
				tr.Extra = map[string]string{}
			}
			tr.Extra[key] = val
		}
	}
	return tr
}

func undash(s string) string {
	if s == "-" {
		return ""
	}
	return s
}

// ---- tree editing -------------------------------------------------------------

// dir is a directory being edited: its entries, with subdirectories loaded
// only along the paths that change. dirty marks a directory whose tree
// object must be rewritten.
type dir struct {
	entries map[string]*entry
	dirty   bool
	loaded  bool
	hash    plumbing.Hash // the tree object this dir came from, if any
}

type entry struct {
	mode filemode.FileMode
	hash plumbing.Hash
	sub  *dir // non-nil once a subdirectory has been loaded for editing
}

func (r *Repo) loadRoot(head plumbing.Hash) (*dir, error) {
	if head.IsZero() {
		return &dir{entries: map[string]*entry{}, loaded: true}, nil
	}
	c, err := object.GetCommit(r.st(), head)
	if err != nil {
		return nil, err
	}
	d := &dir{hash: c.TreeHash}
	return d, r.load(d)
}

// load reads a directory's entries from its tree object.
func (r *Repo) load(d *dir) error {
	if d.loaded {
		return nil
	}
	d.entries = map[string]*entry{}
	d.loaded = true
	if d.hash.IsZero() {
		return nil
	}
	t, err := object.GetTree(r.st(), d.hash)
	if err != nil {
		return err
	}
	for _, e := range t.Entries {
		d.entries[e.Name] = &entry{mode: e.Mode, hash: e.Hash}
	}
	return nil
}

// apply performs one write on the tree model and reports whether anything
// actually changed.
func (r *Repo) apply(root *dir, w FileWrite) (bool, error) {
	clean := path.Clean(w.Path)
	if clean == "." || clean == "/" || strings.HasPrefix(clean, "../") {
		return false, fmt.Errorf("gitstore: bad path %q", w.Path)
	}
	parts := strings.Split(clean, "/")
	d := root
	chain := []*dir{root}
	for _, name := range parts[:len(parts)-1] {
		e := d.entries[name]
		if e == nil {
			if w.Data == nil {
				return false, nil // deleting under a directory that does not exist
			}
			e = &entry{mode: filemode.Dir, sub: &dir{entries: map[string]*entry{}, loaded: true}}
			d.entries[name] = e
		}
		if e.mode != filemode.Dir {
			return false, fmt.Errorf("gitstore: %q is a file in the way of %q", name, w.Path)
		}
		if e.sub == nil {
			e.sub = &dir{hash: e.hash}
			if err := r.load(e.sub); err != nil {
				return false, err
			}
		}
		d = e.sub
		chain = append(chain, d)
	}
	name := parts[len(parts)-1]
	cur := d.entries[name]
	if w.Data == nil {
		if cur == nil {
			return false, nil
		}
		delete(d.entries, name)
	} else {
		h, err := r.putBlob(w.Data)
		if err != nil {
			return false, err
		}
		if cur != nil && cur.mode == filemode.Regular && cur.hash == h {
			return false, nil
		}
		d.entries[name] = &entry{mode: filemode.Regular, hash: h}
	}
	for _, x := range chain {
		x.dirty = true
	}
	return true, nil
}

func (r *Repo) putBlob(data []byte) (plumbing.Hash, error) {
	o := r.st().NewEncodedObject()
	o.SetType(plumbing.BlobObject)
	o.SetSize(int64(len(data)))
	w, err := o.Writer()
	if err != nil {
		return plumbing.ZeroHash, err
	}
	if _, err := w.Write(data); err != nil {
		return plumbing.ZeroHash, err
	}
	if err := w.Close(); err != nil {
		return plumbing.ZeroHash, err
	}
	return r.st().SetEncodedObject(o)
}

// writeTree writes every dirty directory bottom-up and returns the root
// hash. A directory left empty is pruned from its parent.
func (r *Repo) writeTree(d *dir) (plumbing.Hash, error) {
	if !d.dirty {
		return d.hash, nil
	}
	t := &object.Tree{}
	for name, e := range d.entries {
		if e.sub != nil && e.sub.dirty {
			h, err := r.writeTree(e.sub)
			if err != nil {
				return plumbing.ZeroHash, err
			}
			if h.IsZero() {
				delete(d.entries, name) // pruned: nothing left underneath
				continue
			}
			e.hash = h
		}
		t.Entries = append(t.Entries, object.TreeEntry{Name: name, Mode: e.mode, Hash: e.hash})
	}
	if len(t.Entries) == 0 {
		return plumbing.ZeroHash, nil
	}
	sortTreeEntries(t.Entries)
	o := r.st().NewEncodedObject()
	if err := t.Encode(o); err != nil {
		return plumbing.ZeroHash, err
	}
	h, err := r.st().SetEncodedObject(o)
	if err != nil {
		return plumbing.ZeroHash, err
	}
	d.hash = h
	d.dirty = false
	return h, nil
}

// sortTreeEntries puts entries in git's canonical order: byte order of the
// name, with a directory compared as if its name ended in "/".
func sortTreeEntries(es []object.TreeEntry) {
	key := func(e object.TreeEntry) string {
		if e.Mode == filemode.Dir {
			return e.Name + "/"
		}
		return e.Name
	}
	sort.Slice(es, func(i, j int) bool { return key(es[i]) < key(es[j]) })
}

// ErrNotFound is returned by readers for a missing path.
var ErrNotFound = errors.New("gitstore: not found")

// ReadFile returns a file's bytes at the branch tip.
func (r *Repo) ReadFile(p string) ([]byte, error) {
	head := r.Head()
	if head.IsZero() {
		return nil, ErrNotFound
	}
	c, err := object.GetCommit(r.st(), head)
	if err != nil {
		return nil, err
	}
	t, err := c.Tree()
	if err != nil {
		return nil, err
	}
	f, err := t.File(p)
	if err != nil {
		if errors.Is(err, object.ErrFileNotFound) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	rd, err := f.Reader()
	if err != nil {
		return nil, err
	}
	defer rd.Close()
	var buf bytes.Buffer
	if _, err := buf.ReadFrom(rd); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
