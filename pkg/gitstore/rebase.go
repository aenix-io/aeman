package gitstore

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"reflect"
	"slices"
	"sort"
	"time"

	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
	"gopkg.in/yaml.v3"

	"github.com/aenix-io/aeman/pkg/board"
)

// A rejected push is re-applied on the remote's new tip (G10/G11). The
// re-application replays the commits the remote has not seen — they are on
// the branch, so a run that stopped between commit and push loses nothing —
// oldest first, each field by field onto the file as it now is. That is the
// contract the queue's closures gave: writers on different fields of one
// card both land, the same field goes to the replayed write, a create whose
// path already exists is a no-op. Replaying commits rather than closures
// also keeps a move — a create in one repository and a delete in another —
// replayable per repository.

// RebaseResult counts what a replay did.
type RebaseResult struct {
	// Replayed commits were recorded again on the new tip. Dropped ones had
	// nothing left to say there: a create whose path exists, an edit of a
	// card the tip deleted, a change the tip already has.
	Replayed, Dropped int
}

// Rebase moves the branch onto a freshly fetched remote tip and replays the
// local commits the remote has not seen, each keeping its message, trailers,
// author and dates. A tip that shares no history with the branch (a
// rewritten remote) is refused and nothing moves; a tip behind the branch
// changes nothing; a tip ahead of it fast-forwards.
func (r *Repo) Rebase(tip plumbing.Hash) (RebaseResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	// After the replay, never between its reset and its commits.
	defer func() { _ = r.syncJournalHeld(r.Head()) }()
	var res RebaseResult
	head := r.Head()
	if head == tip {
		return res, nil
	}
	if head.IsZero() {
		return res, r.resetLocked(tip)
	}
	ours := map[plumbing.Hash]bool{}
	var chain []*object.Commit // newest first
	if err := r.Walk(head, func(c *object.Commit) (bool, error) {
		ours[c.Hash] = true
		chain = append(chain, c)
		return true, nil
	}); err != nil {
		return res, err
	}
	if ours[tip] {
		return res, nil // the remote is behind us: nothing to replay, the push will bring it up
	}
	base := plumbing.ZeroHash
	if err := r.Walk(tip, func(c *object.Commit) (bool, error) {
		if ours[c.Hash] {
			base = c.Hash
			return false, nil
		}
		return true, nil
	}); err != nil {
		return res, err
	}
	if base.IsZero() {
		return res, fmt.Errorf("gitstore: remote tip %s shares no history with %s", tip, r.branch.Short())
	}
	var replay []*object.Commit
	for _, c := range chain {
		if c.Hash == base {
			break
		}
		replay = append(replay, c)
	}
	if err := r.resetLocked(tip); err != nil {
		return res, err
	}
	restore := func(cause error) (RebaseResult, error) {
		if err := r.resetLocked(head); err != nil {
			return res, errors.Join(cause, fmt.Errorf("restore local head %s: %w", head, err))
		}
		return res, cause
	}
	for i := len(replay) - 1; i >= 0; i-- {
		c := replay[i]
		writes, err := r.replayWrites(c)
		if err != nil {
			return restore(err)
		}
		// Authored by whoever wrote it, when they wrote it; COMMITTED now.
		// The history is read by committer time — a day's record is the
		// newest commit made at or before that evening — so a replay that
		// kept the old stamp could sit a 23:58 commit on top of one from the
		// next morning, and that day would then be read from a tree already
		// holding the next day's work. Git's own rebase does the same.
		committer := c.Committer
		committer.When = time.Now()
		h, err := r.commitLocked(c.Message, c.Author, committer, writes, false, false)
		if err != nil {
			return restore(err)
		}
		if h.IsZero() {
			res.Dropped++
		} else {
			res.Replayed++
		}
	}
	return res, nil
}

// UnpushedCommits lists the local commits the remote has not seen, oldest
// first: from the tip back to the last known remote tip (within the loaded
// history).
func (r *Repo) UnpushedCommits() ([]*object.Commit, error) {
	return r.unpushedFrom(r.Head())
}

// unpushedFrom is UnpushedCommits as seen from head rather than the branch
// tip: a commit about to become the tip is counted before it does. The walk
// stops at the remote tip; when the remote has moved past the branch (a
// fetch brought another replica's push), the tip is not on the branch, and
// the list is cut at the first commit the remote has as well.
func (r *Repo) unpushedFrom(head plumbing.Hash) ([]*object.Commit, error) {
	remoteTip := r.RemoteTip()
	var out []*object.Commit
	reached := false
	err := r.Walk(head, func(c *object.Commit) (bool, error) {
		if c.Hash == remoteTip {
			reached = true
			return false, nil
		}
		out = append(out, c)
		return true, nil
	})
	if err != nil {
		return nil, err
	}
	if !reached && !remoteTip.IsZero() && len(out) > 0 {
		theirs := map[plumbing.Hash]bool{}
		if err := r.Walk(remoteTip, func(c *object.Commit) (bool, error) {
			theirs[c.Hash] = true
			return true, nil
		}); err != nil {
			return nil, err
		}
		for i, c := range out {
			if theirs[c.Hash] {
				out = out[:i]
				break
			}
		}
	}
	slices.Reverse(out)
	return out, nil
}

// replayWrites turns one commit's changes into writes against the current
// tip: for every path it touched, the field-level merge of what it changed
// onto the file as it now is.
func (r *Repo) replayWrites(c *object.Commit) ([]FileWrite, error) {
	changes, err := r.commitChanges(c)
	if err != nil {
		return nil, err
	}
	return r.mergeOntoHead(changes)
}

// fileChange is what one commit did to one path: the file before (Base) and
// after (Ours), nil where it did not exist. It is everything a replay needs
// from the commit, so a commit whose objects are gone can still be replayed
// from it.
type fileChange struct {
	Path string `json:"path"`
	Base []byte `json:"base"`
	Ours []byte `json:"ours"`
}

// commitChanges lists the paths a commit changed against its first parent.
func (r *Repo) commitChanges(c *object.Commit) ([]fileChange, error) {
	var parentTree *object.Tree
	if len(c.ParentHashes) > 0 {
		pc, err := object.GetCommit(r.st(), c.ParentHashes[0])
		if err != nil {
			return nil, err
		}
		if parentTree, err = pc.Tree(); err != nil {
			return nil, err
		}
	}
	ourTree, err := c.Tree()
	if err != nil {
		return nil, err
	}
	diff, err := object.DiffTree(parentTree, ourTree)
	if err != nil {
		return nil, err
	}
	changes := make([]fileChange, 0, len(diff))
	for _, ch := range diff {
		p := ch.To.Name
		if p == "" {
			p = ch.From.Name
		}
		base, err := blobOf(parentTree, p)
		if err != nil {
			return nil, err
		}
		ours, err := blobOf(ourTree, p)
		if err != nil {
			return nil, err
		}
		changes = append(changes, fileChange{Path: p, Base: base, Ours: ours})
	}
	return changes, nil
}

// mergeOntoHead turns changes into writes against the current tip: for
// every path, the field-level merge of what changed onto the file as it now
// is (mergeFile).
func (r *Repo) mergeOntoHead(changes []fileChange) ([]FileWrite, error) {
	headTree, err := r.treeOf(r.Head())
	if err != nil {
		return nil, err
	}
	var writes []FileWrite
	for _, ch := range changes {
		theirs, err := blobOf(headTree, ch.Path)
		if err != nil {
			return nil, err
		}
		if merged, ok := mergeFile(ch.Path, ch.Base, ch.Ours, theirs); ok {
			writes = append(writes, FileWrite{Path: ch.Path, Data: merged})
		}
	}
	return writes, nil
}

// blobOf is a file's content in a tree; nil when the tree is nil or the
// file is not there.
func blobOf(t *object.Tree, p string) ([]byte, error) {
	if t == nil {
		return nil, nil
	}
	f, err := t.File(p)
	if err != nil {
		if errors.Is(err, object.ErrFileNotFound) {
			return nil, nil
		}
		return nil, err
	}
	rd, err := f.Reader()
	if err != nil {
		return nil, err
	}
	defer rd.Close()
	return io.ReadAll(rd)
}

// mergeFile decides what a replayed change to one file becomes on the
// current tip. ok is false when there is nothing to write: the change is
// already there, or the tip has made it moot.
//
//	ours deleted            → delete (no-op if already gone)
//	we created, tip has it  → no-op: a create is idempotent by path (G11)
//	we created, tip has not → our file
//	tip deleted, we edited  → no-op: the delete stands
//	both edited             → field-level: our changed fields onto theirs
//	tip holds a project card or a projects/ file → no-op, whatever we did (H15)
func mergeFile(p string, base, ours, theirs []byte) ([]byte, bool) {
	if retiredOnTip(p, theirs) {
		return nil, false
	}
	switch {
	case ours == nil:
		return nil, theirs != nil
	case theirs == nil:
		return ours, base == nil
	case base == nil:
		return nil, false
	}
	merged, same, mergeable := mergeByKind(p, base, ours, theirs)
	if !mergeable {
		// Not a file this package can read field by field: our version, whole.
		return ours, !bytes.Equal(ours, theirs)
	}
	return merged, !same
}

// retiredOnTip reports a file the board no longer reads, as the tip holds
// it: anything under projects/, or a card file that decodes as a project
// card. A replay leaves such a file exactly as the tip has it — re-encoding
// would drop its column, and our delete would remove a file the repository
// keeps (H15).
func retiredOnTip(p string, theirs []byte) bool {
	if theirs == nil {
		return false
	}
	kind, ids := ParsePath(p)
	switch kind {
	case PathProjectBoard:
		return true
	case PathCard:
		f, err := DecodeCard(ids[len(ids)-1], theirs)
		return err == nil && f.ProjectCard
	}
	return false
}

// mergeByKind applies our changed fields onto theirs for a file of the
// layout and re-encodes canonically; same reports that the result is what
// the tip already holds (compared canonically, so formatting alone never
// makes a commit). mergeable is false for a file that is not of the layout
// or does not parse.
func mergeByKind(p string, base, ours, theirs []byte) (merged []byte, same, mergeable bool) {
	kind, ids := ParsePath(p)
	switch kind {
	case PathCard:
		id := ids[len(ids)-1]
		return mergeTyped(base, ours, theirs, func(d []byte) (CardFile, error) { return DecodeCard(id, d) }, EncodeCard)
	case PathTeam:
		return mergeTyped(base, ours, theirs, DecodeTeam, EncodeTeam)
	case PathCustomer:
		return mergeTyped(base, ours, theirs, DecodeCustomer, EncodeCustomer)
	case PathBoard:
		return mergeTyped(base, ours, theirs, DecodeBoard, EncodeBoard)
	default:
		return nil, false, false
	}
}

// mergeTyped decodes the three versions, sets our changed fields on theirs
// and encodes the result; same compares it with theirs re-encoded.
func mergeTyped[T any](base, ours, theirs []byte, dec func([]byte) (T, error), enc func(T) ([]byte, error)) (merged []byte, same, mergeable bool) {
	b, err1 := dec(base)
	o, err2 := dec(ours)
	t, err3 := dec(theirs)
	if err1 != nil || err2 != nil || err3 != nil {
		return nil, false, false
	}
	canonical, err := enc(t)
	if err != nil {
		return nil, false, false
	}
	m := t
	mergeStruct(&m, b, o)
	if merged, err = enc(m); err != nil {
		return nil, false, false
	}
	return merged, bytes.Equal(merged, canonical), true
}

// mergeStruct sets on dst every exported field where ours differs from base
// — field-level, last write wins per field. Nested structs (a card file's
// card, a team's sprint pointer) merge field by field too; notes merge by
// id and unknown front-matter keys by key, so both sides' additions survive.
func mergeStruct(dst, base, ours any) {
	dv := reflect.ValueOf(dst).Elem()
	bv := reflect.ValueOf(base)
	ov := reflect.ValueOf(ours)
	for i := 0; i < dv.NumField(); i++ {
		if !dv.Type().Field(i).IsExported() {
			continue
		}
		switch f := dv.Field(i).Addr().Interface().(type) {
		case *[]board.Note:
			*f = mergeNotes(bv.Field(i).Interface().([]board.Note), ov.Field(i).Interface().([]board.Note), *f)
		case *[]ExtraField:
			*f = mergeExtra(bv.Field(i).Interface().([]ExtraField), ov.Field(i).Interface().([]ExtraField), *f)
		default:
			if dv.Field(i).Kind() == reflect.Struct && hasExportedField(dv.Field(i).Type()) {
				mergeStruct(dv.Field(i).Addr().Interface(), bv.Field(i).Interface(), ov.Field(i).Interface())
				continue
			}
			if !reflect.DeepEqual(bv.Field(i).Interface(), ov.Field(i).Interface()) {
				dv.Field(i).Set(ov.Field(i))
			}
		}
	}
}

func hasExportedField(t reflect.Type) bool {
	for i := 0; i < t.NumField(); i++ {
		if t.Field(i).IsExported() {
			return true
		}
	}
	return false
}

// mergeNotes applies our note changes onto theirs: notes we added join,
// notes we removed leave, notes we edited take our text; the rest is theirs.
// The result is in id order — ids are ULIDs, so that is time order.
func mergeNotes(base, ours, theirs []board.Note) []board.Note {
	baseBy := map[string]board.Note{}
	for _, n := range base {
		baseBy[n.ID] = n
	}
	oursBy := map[string]board.Note{}
	for _, n := range ours {
		oursBy[n.ID] = n
	}
	out := make([]board.Note, 0, len(theirs)+len(ours))
	seen := map[string]bool{}
	for _, n := range theirs {
		if b, inBase := baseBy[n.ID]; inBase {
			o, kept := oursBy[n.ID]
			if !kept {
				continue
			}
			if o != b {
				n = o
			}
		}
		out = append(out, n)
		seen[n.ID] = true
	}
	for _, n := range ours {
		if _, inBase := baseBy[n.ID]; !inBase && !seen[n.ID] {
			out = append(out, n)
			seen[n.ID] = true
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	if len(out) == 0 {
		return nil
	}
	return out
}

// mergeExtra is mergeNotes for unknown front-matter keys.
func mergeExtra(base, ours, theirs []ExtraField) []ExtraField {
	baseBy := map[string]*yaml.Node{}
	for _, f := range base {
		baseBy[f.Key] = f.Value
	}
	oursBy := map[string]*yaml.Node{}
	for _, f := range ours {
		oursBy[f.Key] = f.Value
	}
	out := make([]ExtraField, 0, len(theirs)+len(ours))
	seen := map[string]bool{}
	for _, f := range theirs {
		if b, inBase := baseBy[f.Key]; inBase {
			o, kept := oursBy[f.Key]
			if !kept {
				continue
			}
			if !nodeEqual(o, b) {
				f.Value = o
			}
		}
		out = append(out, f)
		seen[f.Key] = true
	}
	for _, f := range ours {
		if _, inBase := baseBy[f.Key]; !inBase && !seen[f.Key] {
			out = append(out, f)
			seen[f.Key] = true
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func nodeEqual(a, b *yaml.Node) bool {
	if a == nil || b == nil {
		return a == b
	}
	x, err1 := yaml.Marshal(a)
	y, err2 := yaml.Marshal(b)
	return err1 == nil && err2 == nil && bytes.Equal(x, y)
}
