// Package sales serves aeman's sales module: the store over the sales
// repository, the service every caller shares (REST, MCP), the HTTP handlers
// and the MCP tools. The rules themselves are pure and live in pkg/sales;
// design: docs/design/sales.md.
package sales

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/go-git/go-billy/v5/osfs"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/cache"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/transport"
	"github.com/go-git/go-git/v5/storage/filesystem"
	"gopkg.in/yaml.v3"

	"github.com/aenix-io/aeman/pkg/gitstore"
	model "github.com/aenix-io/aeman/pkg/sales"
)

// The repository layout.
const (
	settingsPath = "sales.yaml"
	companiesDir = "companies"
	peopleDir    = "people"
	touchesDir   = "touches"
	signalsDir   = "signals"
	eventsDir    = "events"
)

func companyPath(id string) string { return companiesDir + "/" + id + ".yaml" }
func personPath(id string) string  { return peopleDir + "/" + id + ".yaml" }
func eventPath(id string) string   { return eventsDir + "/" + id + ".yaml" }

// datedPath files a dated record under its year and month, so no directory
// grows without bound.
func datedPath(dir, id, at string) string {
	ym := "undated"
	if t, ok := model.Day(at); ok {
		ym = t.Format("2006/01")
	}
	return dir + "/" + ym + "/" + id + ".yaml"
}

// Store holds the sales repository in memory over its clone: reads come
// from the cache, every write is one commit applied to the cache at once,
// and a background loop pushes and fetches.
type Store struct {
	repo   *gitstore.Repo
	remote gitstore.Remote
	log    *slog.Logger

	mu   sync.RWMutex
	data model.Dataset
	// paths remembers where each dated record lives, for its delete.
	paths map[string]string

	kick chan struct{}
	// syncMu single-flights a sync round (push, fetch, replay).
	syncMu sync.Mutex
	// writeMu keeps a commit and a replay or push apart: the on-disk
	// storer rewrites the branch ref in place, and a push reading it
	// mid-write finds it empty.
	writeMu sync.Mutex
	// lastErr is the latest sync failure, for health; nil when in step.
	errMu   sync.Mutex
	lastErr error
}

// Open clones the sales repository into dir (or reopens the clone there),
// initialises an empty remote with default settings, and loads it.
func Open(ctx context.Context, dir string, remote gitstore.Remote, opts gitstore.Options, log *slog.Logger) (*Store, error) {
	if log == nil {
		log = slog.Default()
	}
	opts.Dir = dir
	storer := filesystem.NewStorage(osfs.New(dir), cache.NewObjectLRUDefault())
	repo := gitstore.Open(storer, opts)
	if repo.Head().IsZero() {
		cloned, err := gitstore.Clone(ctx, storer, remote, opts, 0)
		switch {
		case err == nil:
			repo = cloned
		case errors.Is(err, gitstore.ErrEmptyRepository) || errors.Is(err, transport.ErrEmptyRemoteRepository):
			// A fresh repository: the first commit is the settings file. The
			// failed clone left an unborn store behind; start from nothing.
			if err := os.RemoveAll(dir); err != nil {
				return nil, fmt.Errorf("sales: reset %s: %w", dir, err)
			}
			if err := os.MkdirAll(dir, 0o750); err != nil {
				return nil, fmt.Errorf("sales: %w", err)
			}
			fresh := filesystem.NewStorage(osfs.New(dir), cache.NewObjectLRUDefault())
			repo, err = gitstore.Init(fresh, opts)
			if err != nil {
				return nil, fmt.Errorf("sales: init %s: %w", remote.URL, err)
			}
			data, err := yaml.Marshal(model.DefaultSettings())
			if err != nil {
				return nil, err
			}
			if _, err := repo.Commit(gitstore.Action{Name: "sales-init", Summary: "sales: start the sales repository"},
				[]gitstore.FileWrite{{Path: settingsPath, Data: data}}); err != nil {
				return nil, fmt.Errorf("sales: first commit: %w", err)
			}
			if err := repo.Push(ctx, remote); err != nil {
				return nil, fmt.Errorf("sales: push the first commit to %s: %w", remote.URL, err)
			}
		default:
			return nil, fmt.Errorf("sales: clone %s: %w", remote.URL, err)
		}
	} else if tip, _, err := repo.Fetch(ctx, remote); err != nil {
		log.Warn("sales: fetch on start failed; serving the local clone", "err", err)
	} else if _, err := repo.Rebase(tip); err != nil {
		return nil, fmt.Errorf("sales: bring the clone up to %s: %w", tip, err)
	}
	s := &Store{repo: repo, remote: remote, log: log, kick: make(chan struct{}, 1)}
	if err := s.reload(); err != nil {
		return nil, err
	}
	return s, nil
}

// reload reads the whole repository at its head into the cache.
func (s *Store) reload() error {
	d, paths, err := load(s.repo)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.data, s.paths = d, paths
	s.mu.Unlock()
	return nil
}

// load decodes every file of the layout at the repository's head. A file
// that does not decode is logged and skipped rather than taking the module
// down: the repository may be edited by hand.
func load(repo *gitstore.Repo) (model.Dataset, map[string]string, error) {
	d := model.Dataset{Settings: model.DefaultSettings()}
	paths := map[string]string{}
	head := repo.Head()
	if head.IsZero() {
		return d, paths, nil
	}
	c, err := repo.CommitObject(head)
	if err != nil {
		return d, paths, err
	}
	tree, err := c.Tree()
	if err != nil {
		return d, paths, err
	}
	err = tree.Files().ForEach(func(f *object.File) error {
		if !strings.HasSuffix(f.Name, ".yaml") {
			return nil
		}
		rd, err := f.Reader()
		if err != nil {
			return err
		}
		raw, err := io.ReadAll(rd)
		_ = rd.Close()
		if err != nil {
			return err
		}
		id := strings.TrimSuffix(path.Base(f.Name), ".yaml")
		top := strings.SplitN(f.Name, "/", 2)[0]
		var derr error
		switch {
		case f.Name == settingsPath:
			st := model.DefaultSettings()
			derr = yaml.Unmarshal(raw, &st)
			d.Settings = st
		case top == companiesDir:
			var x model.Company
			if derr = yaml.Unmarshal(raw, &x); derr == nil {
				x.ID = id
				d.Companies = append(d.Companies, x)
			}
		case top == peopleDir:
			var x model.Person
			if derr = yaml.Unmarshal(raw, &x); derr == nil {
				x.ID = id
				d.People = append(d.People, x)
			}
		case top == touchesDir:
			var x model.Touch
			if derr = yaml.Unmarshal(raw, &x); derr == nil {
				x.ID = id
				d.Touches = append(d.Touches, x)
				paths[id] = f.Name
			}
		case top == signalsDir:
			var x model.Signal
			if derr = yaml.Unmarshal(raw, &x); derr == nil {
				x.ID = id
				d.Signals = append(d.Signals, x)
				paths[id] = f.Name
			}
		case top == eventsDir:
			var x model.Event
			if derr = yaml.Unmarshal(raw, &x); derr == nil {
				x.ID = id
				d.Events = append(d.Events, x)
			}
		}
		if derr != nil {
			slog.Warn("sales: skipping a file that does not decode", "path", f.Name, "err", derr)
		}
		return nil
	})
	if err != nil {
		return d, paths, err
	}
	sort.Slice(d.Companies, func(i, j int) bool {
		return strings.ToLower(d.Companies[i].Name) < strings.ToLower(d.Companies[j].Name)
	})
	sort.Slice(d.People, func(i, j int) bool { return strings.ToLower(d.People[i].Name) < strings.ToLower(d.People[j].Name) })
	sort.Slice(d.Touches, func(i, j int) bool { return d.Touches[i].ID < d.Touches[j].ID })
	sort.Slice(d.Signals, func(i, j int) bool { return d.Signals[i].ID < d.Signals[j].ID })
	sort.Slice(d.Events, func(i, j int) bool { return d.Events[i].Date < d.Events[j].Date })
	return d, paths, nil
}

// Data is a copy of the dataset: the caller may keep and change it.
func (s *Store) Data() model.Dataset {
	s.mu.RLock()
	defer s.mu.RUnlock()
	d := s.data
	d.Companies = append([]model.Company(nil), d.Companies...)
	d.People = append([]model.Person(nil), d.People...)
	d.Touches = append([]model.Touch(nil), d.Touches...)
	d.Signals = append([]model.Signal(nil), d.Signals...)
	d.Events = append([]model.Event(nil), d.Events...)
	return d
}

// Change is one write: records to put (create or replace) and ids to
// remove, per kind.
type Change struct {
	Settings        *model.Settings
	Companies       []model.Company
	People          []model.Person
	Touches         []model.Touch
	Signals         []model.Signal
	Events          []model.Event
	DeleteCompanies []string
	DeletePeople    []string
	DeleteTouches   []string
	DeleteSignals   []string
	DeleteEvents    []string
}

func (c Change) empty() bool {
	return c.Settings == nil && len(c.Companies)+len(c.People)+len(c.Touches)+len(c.Signals)+len(c.Events)+
		len(c.DeleteCompanies)+len(c.DeletePeople)+len(c.DeleteTouches)+len(c.DeleteSignals)+len(c.DeleteEvents) == 0
}

// Apply writes a change as one commit by actor and applies it to the cache.
func (s *Store) Apply(actor, summary string, c Change) error {
	if c.empty() {
		return nil
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	var writes []gitstore.FileWrite
	put := func(p string, v any) error {
		data, err := yaml.Marshal(v)
		if err != nil {
			return err
		}
		writes = append(writes, gitstore.FileWrite{Path: p, Data: data})
		return nil
	}
	if c.Settings != nil {
		if err := put(settingsPath, c.Settings); err != nil {
			return err
		}
	}
	for _, x := range c.Companies {
		if err := put(companyPath(x.ID), x); err != nil {
			return err
		}
	}
	for _, x := range c.People {
		if err := put(personPath(x.ID), x); err != nil {
			return err
		}
	}
	newPaths := map[string]string{}
	for _, x := range c.Touches {
		p := s.paths[x.ID]
		if p == "" {
			p = datedPath(touchesDir, x.ID, x.At)
		}
		newPaths[x.ID] = p
		if err := put(p, x); err != nil {
			return err
		}
	}
	for _, x := range c.Signals {
		p := s.paths[x.ID]
		if p == "" {
			p = datedPath(signalsDir, x.ID, x.At)
		}
		newPaths[x.ID] = p
		if err := put(p, x); err != nil {
			return err
		}
	}
	for _, x := range c.Events {
		if err := put(eventPath(x.ID), x); err != nil {
			return err
		}
	}
	del := func(p string) { writes = append(writes, gitstore.FileWrite{Path: p}) }
	for _, id := range c.DeleteCompanies {
		del(companyPath(id))
	}
	for _, id := range c.DeletePeople {
		del(personPath(id))
	}
	for _, id := range append(append([]string(nil), c.DeleteTouches...), c.DeleteSignals...) {
		if p := s.paths[id]; p != "" {
			del(p)
		}
	}
	for _, id := range c.DeleteEvents {
		del(eventPath(id))
	}
	if _, err := s.repo.Commit(gitstore.Action{Name: "sales", Actor: actor, Summary: "sales: " + summary}, writes); err != nil {
		return fmt.Errorf("sales: commit: %w", err)
	}
	s.applyLocked(c, newPaths)
	select {
	case s.kick <- struct{}{}:
	default:
	}
	return nil
}

// applyLocked mirrors a committed change in the cache.
func (s *Store) applyLocked(c Change, newPaths map[string]string) {
	d := &s.data
	if c.Settings != nil {
		d.Settings = *c.Settings
	}
	d.Companies = upsert(d.Companies, c.Companies, func(x model.Company) string { return x.ID }, c.DeleteCompanies)
	d.People = upsert(d.People, c.People, func(x model.Person) string { return x.ID }, c.DeletePeople)
	d.Touches = upsert(d.Touches, c.Touches, func(x model.Touch) string { return x.ID }, c.DeleteTouches)
	d.Signals = upsert(d.Signals, c.Signals, func(x model.Signal) string { return x.ID }, c.DeleteSignals)
	d.Events = upsert(d.Events, c.Events, func(x model.Event) string { return x.ID }, c.DeleteEvents)
	for id, p := range newPaths {
		s.paths[id] = p
	}
	for _, id := range append(append([]string(nil), c.DeleteTouches...), c.DeleteSignals...) {
		delete(s.paths, id)
	}
}

// upsert replaces records by id, appends new ones and drops the deleted.
func upsert[T any](xs, put []T, id func(T) string, drop []string) []T {
	gone := map[string]bool{}
	for _, d := range drop {
		gone[d] = true
	}
	idx := map[string]int{}
	out := make([]T, 0, len(xs)+len(put))
	for _, x := range xs {
		if gone[id(x)] {
			continue
		}
		idx[id(x)] = len(out)
		out = append(out, x)
	}
	for _, x := range put {
		if i, ok := idx[id(x)]; ok {
			out[i] = x
			continue
		}
		idx[id(x)] = len(out)
		out = append(out, x)
	}
	return out
}

// Run pushes what was committed and fetches what others wrote, until ctx
// ends: right after a write, and on every tick.
func (s *Store) Run(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = time.Minute
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.kick:
		case <-t.C:
		}
		syncCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		err := s.Sync(syncCtx)
		cancel()
		s.errMu.Lock()
		s.lastErr = err
		s.errMu.Unlock()
		if err != nil {
			s.log.Warn("sales: sync failed; will retry", "err", err)
		}
	}
}

// Err is the latest sync failure, nil when the clone is in step.
func (s *Store) Err() error {
	s.errMu.Lock()
	defer s.errMu.Unlock()
	return s.lastErr
}

// Sync fetches the remote, replays local commits onto it when it moved, and
// pushes; the cache is reloaded when the remote brought anything.
func (s *Store) Sync(ctx context.Context) error {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	tip, changed, err := s.repo.Fetch(ctx, s.remote)
	if err != nil {
		return err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if changed {
		if _, err := s.repo.Rebase(tip); err != nil {
			return fmt.Errorf("replay onto %s: %w", tip, err)
		}
		if err := s.reload(); err != nil {
			return err
		}
	}
	if s.repo.Head() == s.repo.RemoteTip() {
		return nil
	}
	if err := s.repo.Push(ctx, s.remote); err != nil {
		return err
	}
	return nil
}

// Head is the commit the cache was read at — for tests and health.
func (s *Store) Head() plumbing.Hash { return s.repo.Head() }
