package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/aenix-io/aeman/pkg/gitstore"
)

// The journals of unpushed commits (gitstore.Options.Journal) live under
// the state directory, one directory per data directory:
// <state>/journal/<key of the absolute --data>/<repository>.json. Two
// processes on two data directories never share a journal, and the lock on
// a data directory is what keeps one process at a time on its journals.
//
// Each journal directory holds a file naming the data directory it belongs
// to, for the warning about journals another directory left behind.

const journalOwnerFile = "data-dir"

// journalDir is where the journals of one data directory live.
func journalDir(state, data string) string {
	abs, err := filepath.Abs(data)
	if err != nil {
		abs = data
	}
	sum := sha256.Sum256([]byte(abs))
	return filepath.Join(state, "journal", hex.EncodeToString(sum[:8]))
}

// prepareJournals makes the journal directory of data under state. It
// names, at WARN, every other data directory whose journal still holds
// writes: the run that made them may not come back to push them.
func prepareJournals(state, data string, log *slog.Logger) (string, error) {
	dir := journalDir(state, data)
	owner := filepath.Join(dir, journalOwnerFile)
	if _, err := os.Stat(owner); err != nil {
		abs, aerr := filepath.Abs(data)
		if aerr != nil {
			abs = data
		}
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return "", fmt.Errorf("state dir: %w", err)
		}
		if err := os.WriteFile(owner, []byte(abs+"\n"), 0o600); err != nil {
			return "", fmt.Errorf("state dir: %w", err)
		}
	}
	reportOtherJournals(filepath.Dir(dir), filepath.Base(dir), log)
	if inside(state, data) {
		log.Warn("the state directory is inside the data directory; whatever cleans the data directory removes the journal of unpushed writes with it",
			"state", state, "data", data)
	}
	return dir, nil
}

// inside says state lies within data and is not data itself — the container
// volume, /data, holds both by design and is not a cache.
func inside(state, data string) bool {
	s, serr := filepath.Abs(state)
	d, derr := filepath.Abs(data)
	if serr != nil || derr != nil || s == d {
		return false
	}
	rel, err := filepath.Rel(d, s)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func reportOtherJournals(root, own string, log *slog.Logger) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.IsDir() || e.Name() == own {
			continue
		}
		dir := filepath.Join(root, e.Name())
		journals, _ := filepath.Glob(filepath.Join(dir, "*.json"))
		if !slices.ContainsFunc(journals, func(j string) bool {
			n, err := gitstore.JournalBacklog(j)
			return n > 0 || err != nil
		}) {
			continue
		}
		data, _ := os.ReadFile(filepath.Join(dir, journalOwnerFile)) //nolint:gosec // under the state directory
		log.Warn("the journal of another data directory holds writes not pushed yet; start aeman on that directory to push them, or remove the journal",
			"dataDir", strings.TrimSpace(string(data)), "journal", dir)
	}
}

// discardClone empties a damaged clone directory whose unpushed commits the
// journal holds, instead of setting it aside.
func discardClone(dir, why, url string, log *slog.Logger) error {
	if err := emptyDir(dir); err != nil {
		return fmt.Errorf("reset clone dir: %w", err)
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return fmt.Errorf("data dir: %w", err)
	}
	log.Warn("clone "+why+"; removed and cloning afresh, its unpushed commits are in the journal", "repo", url)
	return nil
}

// replayJournal brings a repository's journal in line with a clone it just
// opened, fresh or reopened alike: the journal is never shorter than the
// clone, and a replay drops what the branch or the remote already has, so a
// clone whose own replay was cut short gets the rest and a whole one gets
// nothing. A journal that cannot be read is set aside and the start goes on;
// any other failure stops it, as the next commit would otherwise rewrite the
// journal without those writes.
func replayJournal(repo *gitstore.Repo, remote gitstore.Remote, name string, log *slog.Logger) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	res, err := repo.ReplayJournal(ctx, remote)
	switch {
	case err == nil:
		if res.Replayed > 0 {
			log.Info("journal replayed", "repo", name, "replayed", res.Replayed, "dropped", res.Dropped)
		}
		return nil
	case errors.Is(err, gitstore.ErrJournalPending):
		// The store refuses commits until the replay can judge the
		// journal; the sync and the request doors try it again.
		log.Info("the journal of unpushed writes waits for the remote to be replayed; writes are refused until it is", "repo", name, "err", err)
		return nil
	case errors.Is(err, gitstore.ErrJournalCorrupt):
		log.Warn("journal could not be read and was set aside", "repo", name, "err", err)
		return nil
	default:
		return fmt.Errorf("replay the journal of %s: %w", name, err)
	}
}
