// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package dashboard

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRenderTextAndJSON(t *testing.T) {
	ts := time.Date(2026, 12, 22, 10, 30, 0, 0, time.Local)
	snap := Snapshot{
		GeneratedAt: ts,
		Sessions: []Session{
			{
				Agent:          AgentClaude,
				Surface:        SurfaceVSCode,
				SessionID:      "s1",
				State:          StateBusy,
				WorkingDir:     "/Users/alice/dev/repo",
				LastPrompt:     "line1\nline2   extra",
				LastPromptTime: ts,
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

func TestScannerWatch(t *testing.T) {
	claudeDir := filepath.Join(t.TempDir(), ".claude")
	agyDir := filepath.Join(t.TempDir(), ".gemini", "antigravity-cli")
	for _, d := range []string{claudeDir, agyDir} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			t.Fatal(err)
		}
	}

	scanner, err := NewScanner(claudeDir, []string{agyDir}, Filter{IncludeEnded: true})
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	updates := make(chan Snapshot, 8)
	done := make(chan error, 1)
	go func() {
		done <- scanner.Watch(ctx, func(s Snapshot) {
			updates <- s
		})
	}()

	// Initial empty snapshot.
	select {
	case s := <-updates:
		if len(s.Sessions) != 0 {
			t.Fatalf("expected 0 initial sessions, got %d", len(s.Sessions))
		}
	case <-ctx.Done():
		t.Fatal("timed out waiting for initial snapshot")
	}

	// Append a prompt to claude history.jsonl and verify watch emits an update.
	line := fmt.Sprintf(`{"display":"watched prompt","project":"/repo/w","sessionId":"s-watch","timestamp":%d}`+"\n", time.Now().UnixMilli())
	if err := os.WriteFile(filepath.Join(claudeDir, "history.jsonl"), []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}

	for {
		select {
		case s := <-updates:
			if len(s.Sessions) == 1 && s.Sessions[0].SessionID == "s-watch" {
				cancel()
				if err := <-done; err != nil {
					t.Fatalf("Watch returned error: %v", err)
				}
				return
			}
		case <-ctx.Done():
			t.Fatal("timed out waiting for watched snapshot")
		}
	}
}
