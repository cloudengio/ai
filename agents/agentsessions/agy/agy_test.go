// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package agy_test

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"cloudeng.io/ai/agents/agentsessions"
	"cloudeng.io/ai/agents/agentsessions/agy"
	"cloudeng.io/logging/pagedlog"
	"golang.org/x/sys/unix"
)

func collect(t *testing.T, c *agy.Collector, f agentsessions.Filter) ([]agentsessions.Session, []agentsessions.SourceError) {
	t.Helper()
	snap, err := agentsessions.Collect(t.Context(), f, c)
	if err != nil {
		t.Fatal(err)
	}
	return snap.Sessions, snap.Errors
}

func entryTexts(t *testing.T, c agentsessions.Contents) []string {
	t.Helper()
	var texts []string
	for e, err := range agentsessions.Iterate(t.Context(), c, agentsessions.Query{}) {
		if err != nil {
			t.Fatal(err)
		}
		texts = append(texts, e.Kind.String()+":"+e.Text)
	}
	return texts
}

func TestHubDiscoveryVSCode(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "antigravity")
	daemonDir := filepath.Join(dir, "daemon")
	if err := os.MkdirAll(daemonDir, 0o750); err != nil {
		t.Fatal(err)
	}
	// Use the current test process PID so IsProcessAlive returns true.
	pid := os.Getpid()
	hubJSON := fmt.Sprintf(`{"pid":%d,"httpPort":53544,"lsVersion":"2.43.0","subclientType":"hub"}`, pid)
	if err := os.WriteFile(filepath.Join(daemonDir, "hub_53544.json"), []byte(hubJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	deadJSON := `{"pid":99999999,"httpPort":50000,"lsVersion":"2.43.0","subclientType":"hub"}`
	if err := os.WriteFile(filepath.Join(daemonDir, "hub_50000.json"), []byte(deadJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	c, err := agy.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	sessions, errs := collect(t, c, agentsessions.Filter{})
	if len(errs) != 0 {
		t.Fatalf("unexpected errors: %+v", errs)
	}
	if len(sessions) != 1 {
		t.Fatalf("expected 1 live hub session, got %d", len(sessions))
	}
	name, id, ver, surface, gotPID := sessions[0].Agent()
	if name != agy.AgentName || id != "hub-53544" || ver != "2.43.0" || gotPID != pid || surface != agy.SurfaceApp {
		t.Errorf("unexpected hub session: name=%q id=%q ver=%q surface=%q pid=%d", name, id, ver, surface, gotPID)
	}
	if _, err := sessions[0].Contents().Page(t.Context(), agentsessions.Query{}); !errors.Is(err, agentsessions.ErrNoContents) {
		t.Errorf("hub session contents: %v", err)
	}
	if !slices.Contains(c.Surfaces(), agy.SurfaceVSCode) {
		t.Errorf("expected SurfaceVSCode in Surfaces(): %v", c.Surfaces())
	}
}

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
	sessions, errs := collect(t, c, agentsessions.Filter{IncludeEnded: true})
	if len(errs) != 0 {
		t.Fatalf("unexpected errors: %+v", errs)
	}
	byID := make(map[string]agentsessions.Session)
	for _, s := range sessions {
		_, id, _, _, _ := s.Agent()
		byID[id] = s
	}

	endedState, _, _, _ := byID["conv-ended"].State()
	endedPrompt, _, _ := byID["conv-ended"].Prompt()
	if endedState != agentsessions.StateEnded || endedPrompt != "hello agy" {
		t.Errorf("unexpected conv-ended: %+v", byID["conv-ended"])
	}
	activeState, _, _, _ := byID["conv-active"].State()
	activePrompt, _, _ := byID["conv-active"].Prompt()
	if activeState != agentsessions.StateActive || activePrompt != "build dashboard" {
		t.Errorf("unexpected conv-active: %+v", byID["conv-active"])
	}

	if texts, want := entryTexts(t, byID["conv-active"].Contents()), []string{"prompt:build dashboard"}; !slices.Equal(texts, want) {
		t.Errorf("conv-active contents: got %v, want %v", texts, want)
	}

	// Default filter excludes ended sessions.
	activeOnly, errs := collect(t, c, agentsessions.Filter{})
	if len(errs) != 0 || len(activeOnly) != 1 {
		t.Fatalf("unexpected active-only sessions: %+v errs=%+v", activeOnly, errs)
	}
	if _, id, _, _, _ := activeOnly[0].Agent(); id != "conv-active" {
		t.Fatalf("unexpected active-only session id: %q", id)
	}

	// Release child lock and verify conv-active becomes ended.
	_ = stdin.Close()
	_ = cmd.Wait()
	sessions2, _ := collect(t, c, agentsessions.Filter{IncludeEnded: true})
	for _, s := range sessions2 {
		_, id, _, _, _ := s.Agent()
		st, _, _, _ := s.State()
		if id == "conv-active" && st != agentsessions.StateEnded {
			t.Errorf("expected conv-active ended after lock release, got %q", st)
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

func TestSurfacesFromDataDirs(t *testing.T) {
	base := t.TempDir()
	for _, tc := range []struct {
		dir  string
		want []agentsessions.Surface
	}{
		{filepath.Join(base, "antigravity-cli"), []agentsessions.Surface{agy.SurfaceCLI}},
		{filepath.Join(base, "antigravity"), []agentsessions.Surface{agy.SurfaceVSCode, agy.SurfaceApp}},
		{filepath.Join(base, "antigravity") + string(filepath.Separator), []agentsessions.Surface{agy.SurfaceVSCode, agy.SurfaceApp}},
	} {
		c, err := agy.New(tc.dir)
		if err != nil {
			t.Fatal(err)
		}
		if got := c.Surfaces(); !slices.Equal(got, tc.want) {
			t.Errorf("%s: got %v, want %v", tc.dir, got, tc.want)
		}
	}
}

func TestParseHubArgs(t *testing.T) {
	for _, tc := range []struct {
		out  string
		ppid int
		dir  string
	}{
		{"  123 /usr/bin/agy --add-dir=/a/b --port 5\n", 123, "/a/b"},
		{"123 /usr/bin/agy --add-dir=/Users/x/My Projects/app --verbose", 123, "/Users/x/My Projects/app"},
		{"123 /usr/bin/agy --add-dir=/with space/end\n", 123, "/with space/end"},
		{"123 /usr/bin/agy --other-add-dir=/no", 123, ""},
		{"123 /usr/bin/agy", 123, ""},
		{"x /usr/bin/agy --add-dir=/a", 0, "/a"},
		{"", 0, ""},
	} {
		ppid, dir := agy.ParseHubArgs(tc.out)
		if ppid != tc.ppid || dir != tc.dir {
			t.Errorf("%q: got %v %q, want %v %q", tc.out, ppid, dir, tc.ppid, tc.dir)
		}
	}
}

// TestHubInspectionCached checks that a hub's process is inspected only
// when its hub file is new or has changed.
func TestHubInspectionCached(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "antigravity")
	daemonDir := filepath.Join(dir, "daemon")
	if err := os.MkdirAll(daemonDir, 0o750); err != nil {
		t.Fatal(err)
	}
	hub := filepath.Join(daemonDir, "hub_53544.json")
	hubJSON := fmt.Sprintf(`{"pid":%d,"httpPort":53544}`, os.Getpid())
	mtime := time.Now().Add(-time.Hour).Truncate(time.Second)
	writeHub := func(mt time.Time) {
		t.Helper()
		if err := os.WriteFile(hub, []byte(hubJSON), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(hub, mt, mt); err != nil {
			t.Fatal(err)
		}
	}
	writeHub(mtime)

	c, err := agy.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	agy.SetHubInfoFn(c, func(int, agentsessions.Surface) (agentsessions.Surface, string) {
		calls++
		return agy.SurfaceVSCode, "/work"
	})
	check := func(wantCalls int) {
		t.Helper()
		sessions, errs := collect(t, c, agentsessions.Filter{})
		if len(errs) != 0 || len(sessions) != 1 {
			t.Fatalf("sessions %v, errors %v", sessions, errs)
		}
		if _, dir, _ := sessions[0].Prompt(); dir != "/work" {
			t.Errorf("working dir %q", dir)
		}
		if calls != wantCalls {
			t.Errorf("hub inspected %d times, want %d", calls, wantCalls)
		}
	}

	check(1)
	check(1) // unchanged: cached
	writeHub(mtime.Add(time.Minute))
	check(2) // rewritten: inspected again

	// A removed hub is forgotten, so it is inspected again if it reappears.
	if err := os.Remove(hub); err != nil {
		t.Fatal(err)
	}
	if sessions, _ := collect(t, c, agentsessions.Filter{}); len(sessions) != 0 {
		t.Fatalf("removed hub still reported: %v", sessions)
	}
	writeHub(mtime.Add(time.Minute))
	check(3)
}

func TestDecodeTranscriptLine(t *testing.T) {
	for _, tc := range []struct {
		line string
		kind agentsessions.EntryKind
		text string
	}{
		{`{"type":"USER_INPUT","content":"<USER_REQUEST>hi</USER_REQUEST><ctx/>"}`, agentsessions.EntryPrompt, "hi"},
		{`{"type":"PLANNER_RESPONSE","content":"done","thinking":"t"}`, agentsessions.EntryResponse, "done"},
		{`{"type":"PLANNER_RESPONSE","thinking":"t"}`, agentsessions.EntryThinking, "t"},
		{`{"type":"PLANNER_RESPONSE","tool_calls":[{"name":"read_file","args":{"Path":"x"}},{"name":"ls","args":{}}]}`, agentsessions.EntryToolCall, "read_file: {\"Path\":\"x\"}\nls: {}"},
		{`{"type":"GENERIC","content":"output"}`, agentsessions.EntryToolResult, "output"},
		{`{"type":"VIEW_FILE","content":"file"}`, agentsessions.EntryToolResult, "file"},
		{`{"type":"SYSTEM_MESSAGE","content":"sys"}`, agentsessions.EntrySystem, "sys"},
		{`{"type":"ERROR_MESSAGE","error":"API error"}`, agentsessions.EntrySystem, "API error"},
		{`{"type":"ERROR_MESSAGE","error":{"code":1}}`, agentsessions.EntrySystem, `{"code":1}`},
		{`{"type":"ASK_QUESTION","content":"q?"}`, agentsessions.EntryOther, "q?"},
	} {
		e, err := agy.DecodeTranscriptLine([]byte(tc.line))
		if err != nil {
			t.Errorf("%s: %v", tc.line, err)
			continue
		}
		if e.Kind != tc.kind || e.Text != tc.text {
			t.Errorf("%s: got %v %q, want %v %q", tc.line, e.Kind, e.Text, tc.kind, tc.text)
		}
	}
	e, err := agy.DecodeTranscriptLine([]byte(`{"type":"USER_INPUT","created_at":"2026-12-22T11:59:00Z","content":"x"}`))
	if err != nil || !e.Time.Equal(time.Date(2026, 12, 22, 11, 59, 0, 0, time.UTC)) {
		t.Errorf("timestamp: %v %v", e.Time, err)
	}
	for _, line := range []string{
		`{"type":"CHECKPOINT","content":"x"}`,
		`{"type":"CONVERSATION_HISTORY","content":"x"}`,
		`{"type":"PLANNER_RESPONSE"}`,
	} {
		if _, err := agy.DecodeTranscriptLine([]byte(line)); !errors.Is(err, pagedlog.ErrSkip) {
			t.Errorf("%s: expected ErrSkip: %v", line, err)
		}
	}
	if _, err := agy.DecodeTranscriptLine([]byte("not json")); err == nil || errors.Is(err, pagedlog.ErrSkip) {
		t.Errorf("expected a decoding error: %v", err)
	}
}
