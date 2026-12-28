// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package agy_test

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"cloudeng.io/ai/agents/agentsessions"
	"cloudeng.io/ai/agents/agentsessions/agy"
	"golang.org/x/sys/unix"
)

func TestCollectorAndLockProbe(t *testing.T) {
	dir := t.TempDir()
	activeLock := setupAgyTestFixture(t, dir)
	cmd, stdin := startLockHelper(t, activeLock)
	defer func() {
		_ = stdin.Close()
		_ = cmd.Wait()
	}()

	c, err := agy.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	sessions, errs := c.Collect(agentsessions.Filter{IncludeEnded: true})
	if len(errs) != 0 {
		t.Fatalf("unexpected errors: %+v", errs)
	}
	byID := make(map[string]agentsessions.Session)
	for _, s := range sessions {
		byID[s.SessionID()] = s
	}

	if byID["conv-ended"].State() != agentsessions.StateEnded || byID["conv-ended"].LastPrompt() != "hello agy" {
		t.Errorf("unexpected conv-ended: %+v", byID["conv-ended"])
	}
	if byID["conv-active"].State() != agentsessions.StateActive || byID["conv-active"].LastPrompt() != "build dashboard" {
		t.Errorf("unexpected conv-active: %+v", byID["conv-active"])
	}

	// Default filter excludes ended sessions.
	activeOnly, errs := c.Collect(agentsessions.Filter{})
	if len(errs) != 0 || len(activeOnly) != 1 || activeOnly[0].SessionID() != "conv-active" {
		t.Fatalf("unexpected active-only sessions: %+v errs=%+v", activeOnly, errs)
	}

	// Release child lock and verify conv-active becomes ended.
	_ = stdin.Close()
	_ = cmd.Wait()
	sessions2, _ := c.Collect(agentsessions.Filter{IncludeEnded: true})
	for _, s := range sessions2 {
		if s.SessionID() == "conv-active" && s.State() != agentsessions.StateEnded {
			t.Errorf("expected conv-active ended after lock release, got %q", s.State())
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
