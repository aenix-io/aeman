package server

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-git/go-git/v5/plumbing/transport"
	"github.com/go-git/go-git/v5/plumbing/transport/client"
	gitserver "github.com/go-git/go-git/v5/plumbing/transport/server"
	"github.com/go-git/go-git/v5/storage/memory"

	"github.com/aenix-io/aeman/pkg/gitstore"
)

type pausedSyncTransport struct {
	transport.Transport
	fetch   bool
	armed   atomic.Bool
	entered chan struct{}
	resume  chan struct{}
}

func (p *pausedSyncTransport) pause() {
	if p.armed.CompareAndSwap(true, false) {
		close(p.entered)
		<-p.resume
	}
}

func (p *pausedSyncTransport) NewReceivePackSession(ep *transport.Endpoint, auth transport.AuthMethod) (transport.ReceivePackSession, error) {
	if p.fetch && p.armed.Load() {
		return nil, errors.New("push rejected")
	}
	if !p.fetch {
		p.pause()
	}
	return p.Transport.NewReceivePackSession(ep, auth)
}

func (p *pausedSyncTransport) NewUploadPackSession(ep *transport.Endpoint, auth transport.AuthMethod) (transport.UploadPackSession, error) {
	if p.fetch {
		p.pause()
	}
	return p.Transport.NewUploadPackSession(ep, auth)
}

func TestColdReadDoesNotRaceAPendingReplay(t *testing.T) {
	gb, _ := openLostTestBackendCfg(t, 0, io.Discard)
	g := gb.be.git
	setOne(t, gb.be, gb.board, 55)
	d := &g.domains[0]
	fresh, _, err := cloneOrOpen(d.restore.dir, d.remote, d.restore.opts, d.restore.url, g.log)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Repo.Adopt(fresh); err != nil {
		t.Fatal(err)
	}
	g.applyMu.Lock()
	replayed := make(chan error, 1)
	go func() { replayed <- g.storeLost() }()
	waitFor(t, "replay to start", func() bool { return g.restoring.Load() })
	defer func() {
		g.applyMu.Unlock()
		if err := <-replayed; err != nil {
			t.Errorf("replay: %v", err)
		}
	}()
	if g.onlyJournalPending() {
		t.Fatal("a cold read was admitted during a replay")
	}
}

func TestRequestDoorsDoNotWaitForARestore(t *testing.T) {
	gb, cfg := openLostTestBackendCfg(t, 0, io.Discard)
	g := gb.be.git
	g.applyMu.Lock()
	if err := os.RemoveAll(filepath.Join(cfg.DataDir, "repos", "board")); err != nil {
		g.applyMu.Unlock()
		t.Fatal(err)
	}
	restored := make(chan error, 1)
	go func() { restored <- g.storeLost() }()
	waitFor(t, "restore to start", func() bool { return g.restoring.Load() })
	defer func() {
		g.applyMu.Unlock()
		if err := <-restored; err != nil {
			t.Errorf("restore: %v", err)
		}
	}()
	for _, door := range []struct {
		name string
		call func() error
	}{
		{"write", gb.be.refuseLost},
		{"cold read", func() error { _, err := gb.be.loadRestoring(context.Background(), gb.board); return err }},
	} {
		done := make(chan error, 1)
		go func() { done <- door.call() }()
		select {
		case err := <-done:
			if !errors.Is(err, ErrStoreRestoring) && !errors.Is(err, errDataDirLost) {
				t.Fatalf("%s during restore = %v, want a retryable refusal", door.name, err)
			}
		case <-time.After(time.Second):
			t.Fatalf("%s waited for the restore", door.name)
		}
	}
}

func TestRestoreWaitsForTheOldPushAndItsFallbackFetch(t *testing.T) {
	for _, fetch := range []bool{false, true} {
		name := "push"
		if fetch {
			name = "fallback-fetch"
		}
		t.Run(name, func(t *testing.T) {
			const protocol = "pausedrestore"
			url := protocol + "://remotes/" + name + ".git"
			p := &pausedSyncTransport{Transport: gitserver.NewClient(gitserver.MapLoader{url: memory.NewStorage()}), fetch: fetch, entered: make(chan struct{}), resume: make(chan struct{})}
			client.InstallProtocol(protocol, p)
			remote := gitstore.Remote{URL: url}
			seedGitRemote(t, remote)
			cfg := journalConfig(t, remote)
			gb, err := OpenGitBackend(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
			if err != nil {
				t.Fatal(err)
			}
			gb.be.git.pushDelay = 0
			t.Cleanup(func() { _ = gb.Close() })
			setOne(t, gb.be, gb.board, 55)
			p.armed.Store(true)
			pushed := make(chan struct{})
			go func() { _ = gb.be.syncNow(context.Background(), storeKey(gb.board)); close(pushed) }()
			<-p.entered
			var resume sync.Once
			release := func() { resume.Do(func() { close(p.resume) }) }
			defer func() { release(); <-pushed }()
			written := make(chan struct{})
			go func() { defer close(written); setOne(t, gb.be, gb.board, 66) }()
			select {
			case <-written:
			case <-time.After(time.Second):
				release()
				<-written
				t.Fatal("an ordinary write waited for the network")
			}
			dir := filepath.Join(cfg.DataDir, "repos", "board")
			if err := os.RemoveAll(dir); err != nil {
				t.Fatal(err)
			}
			restored := make(chan error, 1)
			go func() { restored <- gb.be.git.storeLost() }()
			waitFor(t, "restore to start", func() bool { return gb.be.git.restoring.Load() })
			select {
			case err := <-restored:
				t.Fatalf("restore replaced a store still used by %s: %v", name, err)
			case <-time.After(100 * time.Millisecond):
			}
			if _, err := os.Stat(filepath.Join(dir, "HEAD")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("clone started before the old %s finished: %v", name, err)
			}
			release()
			<-pushed
			if err := <-restored; err != nil {
				t.Fatalf("restore after %s: %v", name, err)
			}
			if err := gb.be.syncNow(context.Background(), storeKey(gb.board)); err != nil {
				t.Fatal(err)
			}
			if got := progressOfOne(t, gb); got != 66 {
				t.Fatalf("restored progress = %d, want 66", got)
			}
		})
	}
}
