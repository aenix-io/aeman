package gitstore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/storer"
)

// The journal keeps the commits the remote has not seen outside the clone.
// A clone is a cache: its directory may be cleaned while the process runs or
// while it is down, and a commit that lived only there was lost with it.
//
// It is a snapshot, not a log. Every operation that can change the set of
// unpushed commits — a commit, a rebase, a reset, a push — rewrites it from
// the branch (a fetch only moves the remote's tip, which a commit counts as
// pushed only once the branch has it). Once that set is empty the file holds
// no commit, only the head it was written at (JournalCovers). Its size is
// bounded by what the remote has not taken; past Options.JournalMax a new
// commit is refused rather than anything accepted being dropped.
//
// A snapshot is written whole: a temporary file beside it, synced, renamed
// over it, the directory synced. A crash leaves the previous snapshot or the
// next one. The temporary files a crash leaves are removed on the next write.
//
// A commit writes the snapshot that includes it BEFORE the branch moves to
// it, and a snapshot that cannot be written refuses the commit: the journal
// always holds every commit the clone has not pushed, so a damaged clone may
// be thrown away. Every write is made under the repository lock and never in
// the middle of an operation — a rebase passes through a branch reset onto
// the remote tip with none of our commits on it yet, and a snapshot taken
// there would be empty. Nor is it written over a store that is gone: its
// refs are gone with it, so an empty list there means nothing was read, not
// that everything was pushed.
//
// The cost is one snapshot per commit, so while the remote is unreachable
// each commit rewrites everything before it, O(n²) in the backlog; the cap
// bounds that too. An append-only log is the way out if real backlogs ever
// outgrow the cap.

// DefaultJournalMax is the journal cap when Options.JournalMax is zero.
const DefaultJournalMax int64 = 32 << 20

const journalVersion = 1

// ErrJournalFull refuses a commit while the journal is past its cap: the
// remote has not taken what was already accepted, and the journal holds it.
var ErrJournalFull = errors.New("gitstore: the journal of unpushed commits is full; the remote has not taken the earlier writes yet")

// RerunWindow is how far behind a commit the history is looked at when
// another writer's clock may run behind ours: the journal's deepen before a
// replay, and a rerun's look for its group.
const RerunWindow = time.Hour

// ErrJournalWrite refuses a commit whose journal could not be written: the
// commit would otherwise live only in the clone, which may be cleaned away.
var ErrJournalWrite = errors.New("gitstore: the journal of unpushed commits cannot be written")

// ErrJournalPending is a replay that could not judge the journal yet — a
// shallow clone it had to deepen, with the remote out of reach. Nothing is
// replayed and the journal is left as it is; the store keeps refusing
// commits (ErrJournalWrite) until a later ReplayJournal gives it.
var ErrJournalPending = errors.New("gitstore: the journal of unpushed commits waits for the remote to be replayed")

// ErrJournalAmbiguous refuses replay when an ID-less entry may be either a
// distinct unpushed action or an already-pushed action rebased under a new hash.
var ErrJournalAmbiguous = errors.New("gitstore: an ID-less journal entry matches another commit; manual recovery required")

// ErrJournalCorrupt is a journal that cannot be replayed.
var ErrJournalCorrupt = errors.New("gitstore: the journal of unpushed commits cannot be read")

// JournalCorruptError names where a journal that could not be replayed was
// moved, so whoever reads the error can look at it.
type JournalCorruptError struct {
	Path, Aside string
	Err         error
}

func (e *JournalCorruptError) Error() string {
	return fmt.Sprintf("%s: %s, set aside as %s: %v", ErrJournalCorrupt, e.Path, e.Aside, e.Err)
}

func (e *JournalCorruptError) Unwrap() []error { return []error{ErrJournalCorrupt, e.Err} }

type journalFile struct {
	Version int    `json:"version"`
	Branch  string `json:"branch"`
	// Head is the branch tip the snapshot was taken at.
	Head    string          `json:"head"`
	Commits []journalCommit `json:"commits"`
}

type journalCommit struct {
	// Hash names the commit as the clone had it: a branch or remote that
	// already has it — pushed, or on a reopened clone — is not given it
	// again.
	Hash      string       `json:"hash"`
	Message   string       `json:"message"`
	Author    journalSig   `json:"author"`
	Committer journalSig   `json:"committer"`
	Changes   []fileChange `json:"changes"`
}

type journalSig struct {
	Name  string    `json:"name"`
	Email string    `json:"email"`
	When  time.Time `json:"when"`
}

func sigOf(s object.Signature) journalSig {
	return journalSig{Name: s.Name, Email: s.Email, When: s.When}
}

func (s journalSig) signature() object.Signature {
	return object.Signature{Name: s.Name, Email: s.Email, When: s.When}
}

func (r *Repo) journalMax() int64 {
	if r.opts.JournalMax > 0 {
		return r.opts.JournalMax
	}
	return DefaultJournalMax
}

// journalRefuses is Commit's admission: a journal past its cap takes no
// more. The size is the last snapshot's, so one commit may cross the cap.
func (r *Repo) journalRefuses() error {
	if r.opts.Journal == "" {
		return nil
	}
	r.journalMu.Lock()
	defer r.journalMu.Unlock()
	if r.journalSize > r.journalMax() {
		return ErrJournalFull
	}
	return nil
}

// syncJournal rewrites the journal from the branch, taking the repository
// lock; syncJournalHeld is the same with it held, from head.
func (r *Repo) syncJournal() error {
	if r.opts.Journal == "" {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.syncJournalHeld(r.Head())
}

// syncJournalHeld leaves the file alone when the store is gone or the head
// unknown: an empty list read from there says nothing about what was pushed.
// Its failure is kept for JournalErr; a lost store is not the journal's.
func (r *Repo) syncJournalHeld(head plumbing.Hash) error {
	if r.opts.Journal == "" {
		return nil
	}
	if err := r.CheckStore(); err != nil {
		return err
	}
	if head.IsZero() {
		return nil
	}
	r.journalMu.Lock()
	defer r.journalMu.Unlock()
	if !r.journalTaken {
		return errJournalNotTaken
	}
	err := r.writeJournal(head)
	r.journalErr = err
	return err
}

// errJournalNotTaken: the journal may hold commits this store lacks, and is
// not rewritten from it until ReplayJournal has given them.
var errJournalNotTaken = fmt.Errorf("%w: it has not been replayed onto this store yet", ErrJournalWrite)

// journalExists says a journal file is there to be replayed.
func journalExists(path string) bool {
	if path == "" {
		return false
	}
	_, err := os.Stat(path)
	return err == nil
}

func (r *Repo) writeJournal(head plumbing.Hash) error {
	r.removeJournalTemps()
	unpushed, err := r.unpushedFrom(head)
	if err != nil {
		return fmt.Errorf("%w: list unpushed commits: %w", ErrJournalWrite, err)
	}
	j := journalFile{Version: journalVersion, Branch: r.branch.String(), Head: head.String(), Commits: make([]journalCommit, 0, len(unpushed))}
	for _, c := range unpushed {
		changes, err := r.commitChanges(c)
		if err != nil {
			return fmt.Errorf("%w: read %s: %w", ErrJournalWrite, c.Hash, err)
		}
		j.Commits = append(j.Commits, journalCommit{Hash: c.Hash.String(), Message: c.Message, Author: sigOf(c.Author), Committer: sigOf(c.Committer), Changes: changes})
	}
	data, err := json.Marshal(j)
	if err != nil {
		return fmt.Errorf("%w: encode: %w", ErrJournalWrite, err)
	}
	if err := writeSynced(r.opts.Journal, data); err != nil {
		return fmt.Errorf("%w: %w", ErrJournalWrite, err)
	}
	// The cap is on the backlog; a journal with none takes commits.
	r.journalSize = 0
	if len(unpushed) > 0 {
		r.journalSize = int64(len(data))
	}
	return nil
}

// JournalTaken says the store has taken the journal in (ReplayJournal), and
// so may rewrite it and commit.
func (r *Repo) JournalTaken() bool {
	r.journalMu.Lock()
	defer r.journalMu.Unlock()
	return r.journalTaken
}

// JournalErr is the last journal write's failure, nil once a write succeeds:
// commits made while it is set live only in the clone.
func (r *Repo) JournalErr() error {
	r.journalMu.Lock()
	defer r.journalMu.Unlock()
	return r.journalErr
}

// ReplayJournal records every commit of the journal again on the branch, the
// way Rebase replays an unpushed commit: field by field onto the files as
// they now are, keeping message, author and author date. A commit already on
// the branch or the remote's is dropped — by hash, or for one with an action
// ID by author, author date and message — as is one whose changes the tip
// already has. An ID-less entry whose key a pushed commit has is refused with
// ErrJournalAmbiguous; one whose key only unpushed commits have is counted
// off against them (a replay cut short left them). It is safe on any clone —
// a fresh one whose predecessor held those commits, or a reopened one,
// including a fresh clone whose replay was cut short — since the journal is
// written before a commit lands and so is never shorter than the clone. A
// journal that cannot be read is set aside and reported as a
// *JournalCorruptError; the branch is left as it was.
func (r *Repo) ReplayJournal(ctx context.Context, remote Remote) (RebaseResult, error) {
	var res RebaseResult
	if r.opts.Journal == "" {
		return res, nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	data, err := os.ReadFile(r.opts.Journal)
	if errors.Is(err, fs.ErrNotExist) {
		// No journal: the clone is all there is, and the journal starts from
		// it, so commits an older run left unpushed are kept outside it too.
		r.takeJournal()
		return res, r.syncJournalHeld(r.Head())
	}
	if err != nil {
		return res, fmt.Errorf("gitstore: journal: %w", err)
	}
	var j journalFile
	if err := json.Unmarshal(data, &j); err != nil {
		return res, r.takeJournalAside(err)
	}
	if j.Version != journalVersion || j.Branch != r.branch.String() {
		return res, r.takeJournalAside(fmt.Errorf("version %d of branch %q, this store is version %d of %q", j.Version, j.Branch, journalVersion, r.branch))
	}
	if len(j.Commits) == 0 {
		r.takeJournal()
		return res, r.syncJournalHeld(r.Head())
	}
	head := r.Head()
	landed, err := r.landed(ctx, remote, j.Commits)
	if err != nil {
		return res, err
	}
	pushed, given, err := r.givenLocally(j.Commits)
	if err != nil {
		return res, fmt.Errorf("gitstore: journal: %w", err)
	}
	for _, c := range j.Commits {
		if (c.Hash == "" || !landed[c.Hash]) && pushed[c.key()] && ParseTrailers(c.Message).ActionID == "" {
			return res, fmt.Errorf("%w: %s", ErrJournalAmbiguous, c.Hash)
		}
	}
	for _, c := range j.Commits {
		if c.Hash != "" && landed[c.Hash] {
			res.Dropped++
			continue
		}
		if ParseTrailers(c.Message).ActionID == "" {
			// Its key matches no pushed commit (refused above), only unpushed
			// ones a replay cut short gave already: count those off.
			if given[c.key()] > 0 {
				given[c.key()]--
				res.Dropped++
				continue
			}
		} else if landed[c.key()] {
			// Its values are already here, or were pushed and may have been
			// written over since: replaying them would undo that.
			res.Dropped++
			continue
		}
		writes, err := r.mergeOntoHead(c.Changes)
		if err != nil {
			return res, errors.Join(err, r.resetLocked(head))
		}
		// Committed now, as in Rebase: the history is read by committer time.
		committer := c.Committer.signature()
		committer.When = time.Now()
		h, err := r.commitLocked(c.Message, c.Author.signature(), committer, writes, false, false)
		if err != nil {
			return res, errors.Join(err, r.resetLocked(head))
		}
		if h.IsZero() {
			res.Dropped++
		} else {
			res.Replayed++
		}
	}
	r.takeJournal()
	return res, r.syncJournalHeld(r.Head())
}

// JournalCovers says the journal at opts.Journal was written at the commit
// the branch in s points to, and so holds every commit there the remote has
// not taken: the clone may be thrown away. A branch that moved since — a run
// that kept no journal committed — or that cannot be read is not covered.
func JournalCovers(s storer.ReferenceStorer, opts Options) bool {
	j, err := readJournalFile(opts.Journal)
	if err != nil || j.Head == "" {
		return false
	}
	branch := opts.Branch
	if branch == "" {
		branch = defaultBranch
	}
	ref, err := s.Reference(branch)
	return err == nil && j.Branch == branch.String() && ref.Hash().String() == j.Head
}

// JournalBacklog is how many commits the journal at path holds.
func JournalBacklog(path string) (int, error) {
	j, err := readJournalFile(path)
	return len(j.Commits), err
}

func readJournalFile(path string) (journalFile, error) {
	var j journalFile
	if path == "" {
		return j, fs.ErrNotExist
	}
	data, err := os.ReadFile(path) //nolint:gosec // the journal's own path
	if err != nil {
		return j, err
	}
	return j, json.Unmarshal(data, &j)
}

// key names a commit by what a rebase keeps of it: a journal entry another
// run rebased under a new hash is still found by it.
func (c journalCommit) key() string {
	return commitKey(c.Author.Email, c.Author.When, c.Message)
}

func commitKey(email string, when time.Time, msg string) string {
	return fmt.Sprintf("%s\x00%d\x00%s", email, when.Unix(), msg)
}

func (r *Repo) takeJournal() {
	r.journalMu.Lock()
	r.journalTaken = true
	r.journalMu.Unlock()
}

// takeJournalAside sets an unreadable journal aside; the store starts a
// fresh one.
func (r *Repo) takeJournalAside(cause error) error {
	err := r.setJournalAside(cause)
	var bad *JournalCorruptError
	if errors.As(err, &bad) {
		r.takeJournal()
		_ = r.syncJournalHeld(r.Head())
	}
	return err
}

// landed is every commit on the branch or the remote's, by hash and by key,
// deep enough to
// judge the journal by. A shallow clone — what a served one is — cannot see
// past its boundary: an entry pushed before another replica's commit lies
// there, and would read as unpushed. So when an entry is not found and the
// clone is shallow, it is deepened to the journal's oldest commit first.
func (r *Repo) landed(ctx context.Context, remote Remote, commits []journalCommit) (map[string]bool, error) {
	seen, err := r.reachable(r.Head(), r.RemoteTip())
	if err != nil {
		return nil, fmt.Errorf("gitstore: journal: %w", err)
	}
	var oldest time.Time
	missing := false
	for _, c := range commits {
		if (c.Hash == "" || !seen[c.Hash]) && !seen[c.key()] {
			missing = true
		}
		if oldest.IsZero() || c.Committer.When.Before(oldest) {
			oldest = c.Committer.When
		}
	}
	shallow, err := r.st().Shallow()
	if err != nil {
		return nil, fmt.Errorf("gitstore: journal: %w", err)
	}
	if !missing || len(shallow) == 0 {
		return seen, nil
	}
	// As far back as a rerun looks: a deepen by date stops at the first
	// commit older than it, and its parents with it, so a commit on top
	// with a clock behind ours would otherwise hide the entry.
	if err := r.DeepenSince(ctx, remote, oldest.Add(-RerunWindow)); err != nil {
		return nil, fmt.Errorf("%w: deepen to its oldest commit: %w", ErrJournalPending, err)
	}
	if seen, err = r.reachable(r.Head(), r.RemoteTip()); err != nil {
		return nil, fmt.Errorf("gitstore: journal: %w", err)
	}
	return seen, nil
}

// reachable is every commit on the first-parent chains from the given tips,
// within the loaded history, by hash and by key. A commit stored but on
// neither — written by a commit that stopped before the branch moved — is
// not in it.
func (r *Repo) reachable(tips ...plumbing.Hash) (map[string]bool, error) {
	seen := map[string]bool{}
	for _, tip := range tips {
		if tip.IsZero() || seen[tip.String()] {
			continue
		}
		if err := r.Walk(tip, func(c *object.Commit) (bool, error) {
			if seen[c.Hash.String()] {
				return false, nil
			}
			seen[c.Hash.String()] = true
			seen[commitKey(c.Author.Email, c.Author.When, c.Message)] = true
			return true, nil
		}); err != nil {
			return nil, err
		}
	}
	return seen, nil
}

// givenLocally splits what the clone holds for ID-less matching: pushed is
// every commit the remote has, by hash and key; given counts, by key, the
// commits above the remote tip that are no journal entry by hash — a replay
// cut short before it rewrote the journal left them. A run without the
// journal can commit there too; one of its commits takes an entry's place
// only by sharing the entry's author, second and message.
func (r *Repo) givenLocally(commits []journalCommit) (pushed map[string]bool, given map[string]int, err error) {
	pushed, err = r.reachable(r.RemoteTip())
	if err != nil {
		return nil, nil, err
	}
	entries := map[string]bool{}
	for _, c := range commits {
		entries[c.Hash] = true
	}
	given = map[string]int{}
	head := r.Head()
	if head.IsZero() || pushed[head.String()] {
		return pushed, given, nil
	}
	err = r.Walk(head, func(c *object.Commit) (bool, error) {
		if pushed[c.Hash.String()] {
			return false, nil
		}
		if !entries[c.Hash.String()] {
			given[commitKey(c.Author.Email, c.Author.When, c.Message)]++
		}
		return true, nil
	})
	return pushed, given, err
}

// setJournalAside moves an unreadable journal to <journal>.corrupt-<unix
// time>: it may still hold the only copy of a write, so it is kept for a
// person to read rather than deleted.
func (r *Repo) setJournalAside(cause error) error {
	aside := fmt.Sprintf("%s.corrupt-%d", r.opts.Journal, time.Now().UnixNano())
	if err := os.Rename(r.opts.Journal, aside); err != nil {
		// Not ErrJournalCorrupt: nothing was set aside, the store did not
		// take a fresh journal, and it keeps refusing commits.
		return fmt.Errorf("gitstore: the journal %s cannot be read (%w) and cannot be moved aside: %w", r.opts.Journal, cause, err)
	}
	syncDir(filepath.Dir(r.opts.Journal))
	return &JournalCorruptError{Path: r.opts.Journal, Aside: aside, Err: cause}
}

// removeJournalTemps removes this journal's temporary files: any that exist
// outside a write were left by a crash in the middle of one.
func (r *Repo) removeJournalTemps() {
	dir, prefix := filepath.Dir(r.opts.Journal), filepath.Base(r.opts.Journal)+".tmp-"
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), prefix) {
			_ = os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}

// writeSynced replaces path with data so that a crash leaves either the old
// content or the new: a synced temporary file renamed over it, then the
// directory synced so the rename itself survives.
func writeSynced(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("gitstore: journal: %w", err)
	}
	f, err := os.CreateTemp(dir, filepath.Base(path)+".tmp-*")
	if err != nil {
		return fmt.Errorf("gitstore: journal: %w", err)
	}
	tmp := f.Name()
	_, werr := f.Write(data)
	if werr == nil {
		werr = f.Sync()
	}
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr == nil {
		werr = os.Rename(tmp, path)
	}
	if werr != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("gitstore: journal: write %s: %w", path, werr)
	}
	syncDir(dir)
	return nil
}

// syncDir makes a rename or a removal in dir durable. Windows cannot open a
// directory for syncing, and its rename is already durable there.
func syncDir(dir string) {
	if runtime.GOOS == "windows" {
		return
	}
	d, err := os.Open(dir) //nolint:gosec // the journal's own directory
	if err != nil {
		return
	}
	_ = d.Sync()
	_ = d.Close()
}
