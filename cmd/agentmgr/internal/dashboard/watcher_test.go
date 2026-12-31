// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package dashboard

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cloudeng.io/ai/agents/agentsessions"
	"cloudeng.io/ai/agents/agentsessions/agy"
	"cloudeng.io/ai/agents/agentsessions/claude"
)

func TestRenderTextAndJSON(t *testing.T) {
	ts := time.Date(2026, 12, 22, 10, 30, 0, 0, time.Local)
	snap := Snapshot{
		GeneratedAt: ts,
		Sessions: []Session{
			claude.Session{
				ID:         "s1",
				Surface:    claude.SurfaceVSCode,
				StateVal:   StateBusy,
				WorkingDir: "/Users/alice/dev/repo",
				LastPrompt: "line1\nline2   extra",
				PromptTime: ts,
			},
		},
		Errors: []SourceError{{Source: "/tmp/bad", Err: "permission denied"}},
	}

	var buf bytes.Buffer
	if err := RenderText(&buf, snap, "/Users/alice", 0); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, want := range []string{"AGENT", "claude", "vscode", "busy", "~/dev/repo", "line1 line2 extra", "errors:", "/tmp/bad: permission denied"} {
		if !strings.Contains(out, want) {
			t.Errorf("expected %q in text output:\n%s", want, out)
		}
	}

	buf.Reset()
	if err := RenderJSON(&buf, snap); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), `"sessionId": "s1"`) || !strings.Contains(buf.String(), `"errors"`) {
		t.Errorf("unexpected json output:\n%s", buf.String())
	}
}

func TestSessionsWatch(t *testing.T) {
	claudeDir := filepath.Join(t.TempDir(), ".claude")
	agyDir := filepath.Join(t.TempDir(), ".gemini", "antigravity-cli")
	for _, d := range []string{claudeDir, agyDir} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			t.Fatal(err)
		}
	}

	sessions := newTestSessions(t, claudeDir, []string{agyDir}, Filter{IncludeEnded: true})
	defer sessions.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	snap, err := sessions.Collect(ctx)
	if err != nil || len(snap.Sessions) != 0 {
		t.Fatalf("Collect: %v, %v", snap, err)
	}

	errFound := errors.New("found")
	n := 0
	err = sessions.Watch(ctx, func(s Snapshot) error {
		n++
		if n == 1 {
			// Initial empty snapshot: append a prompt to claude's
			// history.jsonl and expect an update.
			if len(s.Sessions) != 0 {
				t.Errorf("expected 0 initial sessions, got %d", len(s.Sessions))
			}
			line := fmt.Sprintf(`{"display":"watched prompt","project":"/repo/w","sessionId":"s-watch","timestamp":%d}`+"\n", time.Now().UnixMilli())
			return os.WriteFile(filepath.Join(claudeDir, "history.jsonl"), []byte(line), 0o600)
		}
		if len(s.Sessions) == 1 {
			if _, id, _, _, _ := s.Sessions[0].Agent(); id == "s-watch" {
				return errFound
			}
		}
		return nil
	})
	if !errors.Is(err, errFound) {
		t.Fatalf("Watch: %v (after %d snapshots)", err, n)
	}

	// Watch returns nil when ctx is cancelled.
	cctx, ccancel := context.WithCancel(ctx)
	ccancel()
	if err := sessions.Watch(cctx, func(Snapshot) error { return nil }); err != nil {
		t.Errorf("Watch with a cancelled context: %v", err)
	}
}

// newTestSessions creates Sessions over a claude collector rooted at
// claudeDir and, if agyDirs is non-empty, an agy collector for agyDirs.
func newTestSessions(t *testing.T, claudeDir string, agyDirs []string, filter Filter) Sessions {
	t.Helper()
	c, err := claude.New(claudeDir)
	if err != nil {
		t.Fatal(err)
	}
	collectors := []agentsessions.Collector{c}
	if len(agyDirs) > 0 {
		a, err := agy.New(agyDirs...)
		if err != nil {
			t.Fatal(err)
		}
		collectors = append(collectors, a)
	}
	return Sessions{Filter: filter, Collectors: collectors}
}
