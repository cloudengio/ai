// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package localfs_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"cloudeng.io/ai/agents/agentsessions"
	"cloudeng.io/ai/agents/agentsessions/localfs"
)

type fileSession struct {
	id, prompt string
}

func (s fileSession) Agent() (name, id, version string, surface agentsessions.Surface, pid int) {
	return "file", s.id, "", "cli", 0
}

func (s fileSession) State() (state string, running bool, started, ended time.Time) {
	return agentsessions.StateActive, true, time.Time{}, time.Time{}
}

func (s fileSession) Prompt() (text, dir string, at time.Time) {
	return s.prompt, "", time.Time{}
}

func (s fileSession) Contents() agentsessions.Contents { return agentsessions.NoContents{} }

func (s fileSession) MarshalJSON() ([]byte, error) { return json.Marshal(s.id) }

// discoverFiles returns a session for every file in dir, whose prompt is the
// file's contents.
func discoverFiles(dir string, calls *atomic.Int32) localfs.DiscoverFunc {
	return func(context.Context) ([]agentsessions.Session, []agentsessions.SourceError) {
		calls.Add(1)
		entries, err := os.ReadDir(dir)
		if err != nil {
			return nil, []agentsessions.SourceError{{Source: dir, Err: err.Error()}}
		}
		var out []agentsessions.Session
		for _, e := range entries {
			buf, _ := os.ReadFile(filepath.Join(dir, e.Name()))
			out = append(out, fileSession{id: e.Name(), prompt: strings.TrimSpace(string(buf))})
		}
		return out, nil
	}
}

func nextEvent(t *testing.T, sub agentsessions.Subscription) agentsessions.Event {
	t.Helper()
	select {
	case ev, ok := <-sub.C():
		if !ok {
			t.Fatal("subscription ended")
		}
		return ev
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for an event")
	}
	return agentsessions.Event{}
}

func expectEvent(t *testing.T, sub agentsessions.Subscription, kind agentsessions.EventKind, id string) {
	t.Helper()
	ev := nextEvent(t, sub)
	if ev.Kind != kind || (ev.Session != nil && agentsessions.KeyOf(ev.Session).ID != id) {
		t.Fatalf("got event %v, want %v for %q", ev, kind, id)
	}
}

func writeFile(t *testing.T, path, data string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestMonitor(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "a"), "first")
	var calls atomic.Int32
	m := localfs.NewMonitor(discoverFiles(dir, &calls), func() []string { return []string{dir} },
		localfs.WithDebounce(10*time.Millisecond),
		localfs.WithRescanInterval(time.Hour),
		localfs.WithCapacity(16))
	defer m.Close()
	if calls.Load() != 0 {
		t.Fatal("discovery ran before there were subscribers")
	}
	sub, err := m.Subscribe(t.Context(), agentsessions.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	expectEvent(t, sub, agentsessions.Existing, "a")
	expectEvent(t, sub, agentsessions.Synced, "")
	writeFile(t, filepath.Join(dir, "b"), "second")
	expectEvent(t, sub, agentsessions.Added, "b")
	if err := os.Remove(filepath.Join(dir, "a")); err != nil {
		t.Fatal(err)
	}
	expectEvent(t, sub, agentsessions.Removed, "a")
	sub.Close()

	// Once the last subscription has ended, discovery stops.
	n := calls.Load()
	writeFile(t, filepath.Join(dir, "c"), "third")
	time.Sleep(100 * time.Millisecond)
	if got := calls.Load(); got != n {
		t.Errorf("discovery ran without subscribers: %v != %v", got, n)
	}

	// A new subscription discovers the current sessions.
	snap, err := agentsessions.Collect(t.Context(), agentsessions.Filter{}, collector{m})
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Sessions) != 2 {
		t.Errorf("sessions: %v", snap.Sessions)
	}
}

func TestMonitorRescan(t *testing.T) {
	dir := t.TempDir()
	var calls atomic.Int32
	// The watched path does not exist, so only rescans find changes.
	m := localfs.NewMonitor(discoverFiles(dir, &calls), func() []string { return []string{filepath.Join(dir, "missing")} },
		localfs.WithRescanInterval(20*time.Millisecond))
	defer m.Close()
	sub, err := m.Subscribe(t.Context(), agentsessions.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	if ev := nextEvent(t, sub); ev.Kind != agentsessions.Synced {
		t.Fatalf("unexpected event: %v", ev)
	}
	if err := os.WriteFile(filepath.Join(dir, "a"), []byte("first"), 0o600); err != nil {
		t.Fatal(err)
	}
	if ev := nextEvent(t, sub); ev.Kind != agentsessions.Added {
		t.Fatalf("unexpected event: %v", ev)
	}
}

// collector adapts a Monitor to agentsessions.Collector.
type collector struct{ *localfs.Monitor }

func (collector) Name() string                      { return "file" }
func (collector) Surfaces() []agentsessions.Surface { return []agentsessions.Surface{"cli"} }
