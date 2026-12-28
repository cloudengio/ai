// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package agentsessions_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"cloudeng.io/ai/agents/agentsessions"
	"cloudeng.io/cmdutil/flags"
)

func TestFilterAndSort(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	sessions := []agentsessions.Session{
		agentsessions.SessionInfo{
			AgentName:    "alpha",
			SurfaceType:  agentsessions.SurfaceVSCode,
			ID:           "old-active",
			SessionState: agentsessions.StateIdle,
			PromptTime:   now.Add(-48 * time.Hour),
			Start:        now.Add(-48 * time.Hour),
		},
		agentsessions.SessionInfo{
			AgentName:    "alpha",
			SurfaceType:  agentsessions.SurfaceCLI,
			ID:           "old-ended",
			SessionState: agentsessions.StateEnded,
			PromptTime:   now.Add(-48 * time.Hour),
			Start:        now.Add(-49 * time.Hour),
			End:          now.Add(-48 * time.Hour),
		},
		agentsessions.SessionInfo{
			AgentName:    "beta",
			SurfaceType:  agentsessions.SurfaceCLI,
			ID:           "recent",
			SessionState: agentsessions.StateEnded,
			PromptTime:   now.Add(-1 * time.Hour),
			Start:        now.Add(-2 * time.Hour),
			End:          now.Add(-1 * time.Hour),
		},
	}

	// Default excludes ended sessions.
	gotDefault := agentsessions.FilterAndSort(sessions, agentsessions.Filter{}, now)
	if len(gotDefault) != 1 || gotDefault[0].SessionID() != "old-active" {
		t.Fatalf("expected only active session by default, got %+v", gotDefault)
	}

	// IncludeEnded + Since retains active and recent ended.
	got := agentsessions.FilterAndSort(sessions, agentsessions.Filter{IncludeEnded: true, Since: 24 * time.Hour}, now)
	if len(got) != 2 || got[0].SessionID() != "recent" || got[1].SessionID() != "old-active" {
		t.Fatalf("unexpected IncludeEnded+Since result: %+v", got)
	}

	// Surfaces slice filter.
	gotSurfaces := agentsessions.FilterAndSort(sessions, agentsessions.Filter{
		IncludeEnded: true,
		Surfaces:     []agentsessions.Surface{agentsessions.SurfaceVSCode},
	}, now)
	if len(gotSurfaces) != 1 || gotSurfaces[0].SessionID() != "old-active" {
		t.Fatalf("unexpected Surfaces=[vscode] result: %+v", gotSurfaces)
	}

	// Agents list filter.
	gotBeta := agentsessions.FilterAndSort(sessions, agentsessions.Filter{IncludeEnded: true, Agents: []string{"beta"}}, now)
	if len(gotBeta) != 1 || gotBeta[0].SessionID() != "recent" {
		t.Fatalf("unexpected Agents=[beta] result: %+v", gotBeta)
	}
	gotBoth := agentsessions.FilterAndSort(sessions, agentsessions.Filter{IncludeEnded: true, Agents: []string{"alpha", "beta"}}, now)
	if len(gotBoth) != 3 {
		t.Fatalf("unexpected Agents=[alpha,beta] result: %+v", gotBoth)
	}
}

func TestFilterTimeIntervals(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	sessions := []agentsessions.Session{
		agentsessions.SessionInfo{
			AgentName:    "alpha",
			SurfaceType:  agentsessions.SurfaceCLI,
			ID:           "old-ended",
			SessionState: agentsessions.StateEnded,
			PromptTime:   now.Add(-48 * time.Hour),
			Start:        now.Add(-49 * time.Hour),
			End:          now.Add(-48 * time.Hour),
		},
		agentsessions.SessionInfo{
			AgentName:    "beta",
			SurfaceType:  agentsessions.SurfaceCLI,
			ID:           "recent",
			SessionState: agentsessions.StateEnded,
			PromptTime:   now.Add(-1 * time.Hour),
			Start:        now.Add(-2 * time.Hour),
			End:          now.Add(-1 * time.Hour),
		},
	}

	var startedIV flags.TimeInterval
	if err := startedIV.Set("2026-12-22.."); err != nil {
		t.Fatal(err)
	}
	gotStarted := agentsessions.FilterAndSort(sessions, agentsessions.Filter{IncludeEnded: true, Started: startedIV}, now)
	if len(gotStarted) != 1 || gotStarted[0].SessionID() != "recent" {
		t.Fatalf("unexpected Started interval result: %+v", gotStarted)
	}

	var endedIV flags.TimeInterval
	if err := endedIV.Set("2026-12-20..2026-12-20"); err != nil {
		t.Fatal(err)
	}
	gotEnded := agentsessions.FilterAndSort(sessions, agentsessions.Filter{Ended: endedIV}, now)
	if len(gotEnded) != 1 || gotEnded[0].SessionID() != "old-ended" {
		t.Fatalf("unexpected Ended interval result: %+v", gotEnded)
	}
}

type mockCollector struct {
	name string
	dir  string
	file string
}

func (m *mockCollector) Name() string { return m.name }
func (m *mockCollector) Surfaces() []agentsessions.Surface {
	return []agentsessions.Surface{agentsessions.SurfaceCLI}
}
func (m *mockCollector) WatchPaths() []string { return []string{m.dir} }
func (m *mockCollector) Collect(f agentsessions.Filter) ([]agentsessions.Session, []agentsessions.SourceError) {
	data, err := os.ReadFile(m.file)
	if err != nil || len(data) == 0 {
		return nil, nil
	}
	s := agentsessions.SessionInfo{
		AgentName:    m.name,
		SurfaceType:  agentsessions.SurfaceCLI,
		ID:           "s-watch",
		SessionState: agentsessions.StateActive,
		Prompt:       string(data),
		PromptTime:   time.Now(),
	}
	if !agentsessions.MatchesFilter(s, f, time.Now()) {
		return nil, nil
	}
	return []agentsessions.Session{s}, nil
}

func TestScanner(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "state.txt")
	scanner := agentsessions.NewScanner(agentsessions.Filter{IncludeEnded: true}, &mockCollector{
		name: "mock",
		dir:  dir,
		file: file,
	})
	defer func() { _ = scanner.Close() }()
	if !scanner.Scan(t.Context()) {
		t.Fatal("expected initial Scan(ctx) to return true")
	}
	if len(scanner.Data().Sessions) != 0 {
		t.Fatalf("expected 0 sessions before file write")
	}
	if scanner.Scan(t.Context()) {
		t.Fatal("expected second Scan(ctx) to return false")
	}
	if err := scanner.Err(); err != nil {
		t.Fatalf("unexpected scanner error: %v", err)
	}
}

func TestWatcher(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "state.txt")
	scanner := agentsessions.NewScanner(agentsessions.Filter{IncludeEnded: true}, &mockCollector{
		name: "mock",
		dir:  dir,
		file: file,
	})

	watcher := agentsessions.NewWatcher(
		scanner,
		agentsessions.WithDebounce(20*time.Millisecond),
		agentsessions.WithRescanInterval(5*time.Second),
	)

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	updates := make(chan agentsessions.Snapshot, 8)
	go func() {
		for snap := range watcher.Watch(ctx) {
			updates <- snap
		}
	}()

	select {
	case s := <-updates:
		if len(s.Sessions) != 0 {
			t.Fatalf("expected 0 initial sessions, got %d", len(s.Sessions))
		}
	case <-ctx.Done():
		t.Fatal("timed out waiting for initial snapshot")
	}

	if err := os.WriteFile(file, []byte("watched prompt"), 0o600); err != nil {
		t.Fatal(err)
	}

	for {
		select {
		case s := <-updates:
			if len(s.Sessions) == 1 && s.Sessions[0].SessionID() == "s-watch" {
				cancel()
				if err := watcher.Err(); err != nil {
					t.Fatal(err)
				}
				return
			}
		case <-ctx.Done():
			t.Fatal("timed out waiting for watched session update")
		}
	}
}
