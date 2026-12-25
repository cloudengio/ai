// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package dashboard

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"cloudeng.io/cmdutil/flags"
	"golang.org/x/sys/unix"
)

func TestClaudeCollector(t *testing.T) {
	dir := t.TempDir()
	setupClaudeTestFixture(t, dir)

	c, err := NewClaudeCollector(dir)
	if err != nil {
		t.Fatal(err)
	}
	c.isAliveFn = func(pid int, _ string) bool { return pid == 101 }

	sessions, errs := c.Collect()
	if len(errs) != 0 {
		t.Fatalf("unexpected errors: %+v", errs)
	}
	byID := make(map[string]Session)
	for _, s := range sessions {
		byID[s.SessionID] = s
	}

	sv := byID["s-vscode"]
	if sv.Surface != SurfaceVSCode || sv.State != StateBusy || sv.WorkingDir != "/repo/a" {
		t.Errorf("unexpected s-vscode session: %+v", sv)
	}
	if sv.LastPrompt != "[Pasted text #1] fix the bug in main.go" {
		t.Errorf("unexpected pasted prompt: %q", sv.LastPrompt)
	}
	if sd := byID["s-dead"]; sd.State != StateEnded {
		t.Errorf("expected s-dead ended, got %q", sd.State)
	}
	st := byID["s-transcript"]
	if st.Surface != SurfaceVSCode || st.WorkingDir != "/repo/tr" || st.LastPrompt != "from transcript" {
		t.Errorf("unexpected s-transcript session: %+v", st)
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

func TestAgyCollectorAndLockProbe(t *testing.T) {
	dir := t.TempDir()
	activeLock := setupAgyTestFixture(t, dir)
	cmd, stdin := startLockHelper(t, activeLock)
	defer func() {
		_ = stdin.Close()
		_ = cmd.Wait()
	}()

	c, err := NewAgyCollector(dir)
	if err != nil {
		t.Fatal(err)
	}
	sessions, errs := c.Collect()
	if len(errs) != 0 {
		t.Fatalf("unexpected errors: %+v", errs)
	}
	byID := make(map[string]Session)
	for _, s := range sessions {
		byID[s.SessionID] = s
	}

	if byID["conv-ended"].State != StateEnded || byID["conv-ended"].LastPrompt != "hello agy" {
		t.Errorf("unexpected conv-ended: %+v", byID["conv-ended"])
	}
	if byID["conv-active"].State != StateActive || byID["conv-active"].LastPrompt != "build dashboard" {
		t.Errorf("unexpected conv-active: %+v", byID["conv-active"])
	}

	// Release child lock and verify conv-active becomes ended.
	_ = stdin.Close()
	_ = cmd.Wait()
	sessions2, _ := c.Collect()
	for _, s := range sessions2 {
		if s.SessionID == "conv-active" && s.State != StateEnded {
			t.Errorf("expected conv-active ended after lock release, got %q", s.State)
		}
	}
}

func setupAgyTestFixture(t *testing.T, dir string) string {
	t.Helper()
	presDir := filepath.Join(dir, "presence")
	brainDir := filepath.Join(dir, "brain", "conv-active", ".system_generated", "logs")
	for _, d := range []string{presDir, brainDir} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			t.Fatal(err)
		}
	}

	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	hist := fmt.Sprintf(`{"conversationId":"conv-ended","display":"hello agy","timestamp":%d,"workspace":"/ws/one"}`+"\n", now.Add(-time.Hour).UnixMilli())
	if err := os.WriteFile(filepath.Join(dir, "history.jsonl"), []byte(hist), 0o600); err != nil {
		t.Fatal(err)
	}

	// Transcript fallback for conv-active (which has no history.jsonl entry).
	tr := `{"type":"USER_INPUT","created_at":"2026-12-22T11:59:00Z","content":"<USER_REQUEST>\nbuild dashboard\n</USER_REQUEST>"}` + "\n"
	if err := os.WriteFile(filepath.Join(brainDir, "transcript.jsonl"), []byte(tr), 0o600); err != nil {
		t.Fatal(err)
	}

	// Empty unlocked lock file for conv-ended.
	endedLock := filepath.Join(presDir, "conv-ended.lock")
	if err := os.WriteFile(endedLock, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	activeLock := filepath.Join(presDir, "conv-active.lock")
	if err := os.WriteFile(activeLock, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	return activeLock
}

func startLockHelper(t *testing.T, lockPath string) (*exec.Cmd, io.WriteCloser) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestLockHelperProcess$", "--", lockPath) //#nosec G204,G702 -- test helper
	cmd.Env = append(os.Environ(), "AGENTMGR_LOCK_HELPER=1")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	ready := make([]byte, 2)
	if _, err := stdout.Read(ready); err != nil {
		t.Fatal(err)
	}
	return cmd, stdin
}

func TestLockHelperProcess(_ *testing.T) {
	if os.Getenv("AGENTMGR_LOCK_HELPER") != "1" {
		return
	}
	lockPath := os.Args[len(os.Args)-1]
	f, err := os.OpenFile(lockPath, os.O_RDWR|os.O_CREATE, 0o600) //#nosec G304,G703 -- test helper
	if err != nil {
		os.Exit(2)
	}
	lk := unix.Flock_t{Type: unix.F_WRLCK, Whence: 0, Start: 0, Len: 0}
	if err := unix.FcntlFlock(f.Fd(), unix.F_SETLK, &lk); err != nil {
		os.Exit(3)
	}
	_, _ = os.Stdout.Write([]byte("ok"))
	_, _ = os.Stdin.Read(make([]byte, 1))
	os.Exit(0)
}

func TestFilterAndSort(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	sessions := []Session{
		{
			Agent:          AgentClaude,
			Surface:        SurfaceVSCode,
			SessionID:      "old-active",
			State:          StateIdle,
			LastPromptTime: now.Add(-48 * time.Hour),
			StartedAt:      now.Add(-48 * time.Hour),
		},
		{
			Agent:          AgentClaude,
			Surface:        SurfaceCLI,
			SessionID:      "old-ended",
			State:          StateEnded,
			LastPromptTime: now.Add(-48 * time.Hour),
			StartedAt:      now.Add(-49 * time.Hour),
			EndedAt:        now.Add(-48 * time.Hour),
		},
		{
			Agent:          AgentAgy,
			Surface:        SurfaceCLI,
			SessionID:      "recent",
			State:          StateEnded,
			LastPromptTime: now.Add(-1 * time.Hour),
			StartedAt:      now.Add(-2 * time.Hour),
			EndedAt:        now.Add(-1 * time.Hour),
		},
	}

	// Default excludes ended sessions.
	gotDefault := FilterAndSort(sessions, Filter{}, now)
	if len(gotDefault) != 1 || gotDefault[0].SessionID != "old-active" {
		t.Fatalf("expected only active session by default, got %+v", gotDefault)
	}

	// IncludeEnded + Since retains active and recent ended.
	got := FilterAndSort(sessions, Filter{IncludeEnded: true, Since: 24 * time.Hour}, now)
	if len(got) != 2 || got[0].SessionID != "recent" || got[1].SessionID != "old-active" {
		t.Fatalf("unexpected IncludeEnded+Since result: %+v", got)
	}

	// Started interval.
	var startedIV flags.TimeInterval
	if err := startedIV.Set("2026-12-22.."); err != nil {
		t.Fatal(err)
	}
	gotStarted := FilterAndSort(sessions, Filter{IncludeEnded: true, Started: startedIV}, now)
	if len(gotStarted) != 1 || gotStarted[0].SessionID != "recent" {
		t.Fatalf("unexpected Started interval result: %+v", gotStarted)
	}

	// Ended interval (implicitly includes ended sessions).
	var endedIV flags.TimeInterval
	if err := endedIV.Set("2026-12-20..2026-12-20"); err != nil {
		t.Fatal(err)
	}
	gotEnded := FilterAndSort(sessions, Filter{Ended: endedIV}, now)
	if len(gotEnded) != 1 || gotEnded[0].SessionID != "old-ended" {
		t.Fatalf("unexpected Ended interval result: %+v", gotEnded)
	}

	// Agents list filter.
	gotAgy := FilterAndSort(sessions, Filter{IncludeEnded: true, Agents: []string{AgentAgy}}, now)
	if len(gotAgy) != 1 || gotAgy[0].SessionID != "recent" {
		t.Fatalf("unexpected Agents=[agy] result: %+v", gotAgy)
	}
	gotBoth := FilterAndSort(sessions, Filter{IncludeEnded: true, Agents: []string{AgentClaude, AgentAgy}}, now)
	if len(gotBoth) != 3 {
		t.Fatalf("unexpected Agents=[claude,agy] result: %+v", gotBoth)
	}
}
