// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package claude

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"cloudeng.io/ai/agents/agentsessions"
)

func TestCollector(t *testing.T) {
	dir := t.TempDir()
	setupClaudeTestFixture(t, dir)

	c, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	c.isAliveFn = func(pid int, _ string) bool { return pid == 101 }

	sessions, errs := c.Collect(agentsessions.Filter{IncludeEnded: true})
	if len(errs) != 0 {
		t.Fatalf("unexpected errors: %+v", errs)
	}
	byID := make(map[string]agentsessions.Session)
	for _, s := range sessions {
		byID[s.SessionID()] = s
	}

	sv := byID["s-vscode"]
	if sv.Surface() != agentsessions.SurfaceVSCode || sv.State() != agentsessions.StateBusy || sv.WorkingDir() != "/repo/a" {
		t.Errorf("unexpected s-vscode session: %+v", sv)
	}
	if sv.LastPrompt() != "[Pasted text #1] fix the bug in main.go" {
		t.Errorf("unexpected pasted prompt: %q", sv.LastPrompt())
	}
	if sd := byID["s-dead"]; sd.State() != agentsessions.StateEnded {
		t.Errorf("expected s-dead ended, got %q", sd.State())
	}
	st := byID["s-transcript"]
	if st.Surface() != agentsessions.SurfaceVSCode || st.WorkingDir() != "/repo/tr" || st.LastPrompt() != "from transcript" {
		t.Errorf("unexpected s-transcript session: %+v", st)
	}

	// Verify lowest-level filtering by surface and running state.
	runningOnly, errs := c.Collect(agentsessions.Filter{Surfaces: []agentsessions.Surface{agentsessions.SurfaceVSCode}})
	if len(errs) != 0 || len(runningOnly) != 1 || runningOnly[0].SessionID() != "s-vscode" {
		t.Fatalf("unexpected filtered sessions: %+v errs=%+v", runningOnly, errs)
	}
}

func setupClaudeTestFixture(t *testing.T, dir string) {
	t.Helper()
	for _, sub := range []string{"sessions", "projects/proj-a"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o750); err != nil {
			t.Fatal(err)
		}
	}

	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	ts1 := now.Add(-10 * time.Minute).UnixMilli()
	ts2 := now.Add(-2 * time.Minute).UnixMilli()

	// Running VSCode session (pid 101 alive) + dead session (pid 202).
	if err := os.WriteFile(filepath.Join(dir, "sessions", "101.json"), []byte(fmt.Sprintf(
		`{"pid":101,"procStart":"Tue Dec 22 10:00:00 2026","sessionId":"s-vscode","cwd":"/repo/a","startedAt":%d,"entrypoint":"claude-vscode","status":"busy","version":"2.1.353"}`, ts1,
	)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sessions", "202.json"), []byte(
		`{"pid":202,"procStart":"old","sessionId":"s-dead","cwd":"/repo/dead","entrypoint":"cli","status":"idle"}`,
	), 0o600); err != nil {
		t.Fatal(err)
	}
	// Secret .key file must be ignored.
	if err := os.WriteFile(filepath.Join(dir, "sessions", "101.abc.key"), []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}

	// History with pastedContents for s-vscode.
	hist := fmt.Sprintf(
		`{"display":"[Pasted text #1]","pastedContents":{"1":{"content":"fix the bug in main.go"}},"project":"/repo/a","sessionId":"s-vscode","timestamp":%d}`+"\n"+
			`{"display":"old cli prompt","project":"/repo/dead","sessionId":"s-dead","timestamp":%d}`+"\n",
		ts2, ts1,
	)
	if err := os.WriteFile(filepath.Join(dir, "history.jsonl"), []byte(hist), 0o600); err != nil {
		t.Fatal(err)
	}

	// Transcript-only session s-transcript.
	trPath := filepath.Join(dir, "projects", "proj-a", "s-transcript.jsonl")
	tr := fmt.Sprintf(
		`{"type":"assistant","timestamp":"2026-12-22T11:55:00Z"}` + "\n" +
			`{"type":"user","timestamp":"2026-12-22T11:54:00Z","cwd":"/repo/tr","entrypoint":"claude-vscode","sessionId":"s-transcript","message":{"role":"user","content":"from transcript"}}` + "\n",
	)
	if err := os.WriteFile(trPath, []byte(tr), 0o600); err != nil {
		t.Fatal(err)
	}
}
