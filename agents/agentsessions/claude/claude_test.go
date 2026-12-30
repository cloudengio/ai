// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package claude

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"cloudeng.io/ai/agents/agentsessions"
	"cloudeng.io/ai/agents/agentsessions/localfs"
	"cloudeng.io/logging/pagedlog"
)

func TestCollector(t *testing.T) {
	dir := t.TempDir()
	setupClaudeTestFixture(t, dir)

	c, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	c.isAliveFn = func(pid int, _ string) bool { return pid == 101 }

	sessions, errs := collect(t, c, agentsessions.Filter{IncludeEnded: true})
	if len(errs) != 0 {
		t.Fatalf("unexpected errors: %+v", errs)
	}
	byID := make(map[string]agentsessions.Session)
	for _, s := range sessions {
		_, id, _, _, _ := s.Agent()
		byID[id] = s
	}

	sv := byID["s-vscode"]
	_, _, _, svSurf, _ := sv.Agent()
	svState, _, _, _ := sv.State()
	svPrompt, svDir, _ := sv.Prompt()
	if svSurf != SurfaceVSCode || svState != agentsessions.StateBusy || svDir != "/repo/a" {
		t.Errorf("unexpected s-vscode session: %+v", sv)
	}
	if svPrompt != "[Pasted text #1] fix the bug in main.go" {
		t.Errorf("unexpected pasted prompt: %q", svPrompt)
	}
	sdState, _, _, _ := byID["s-dead"].State()
	if sdState != agentsessions.StateEnded {
		t.Errorf("expected s-dead ended, got %q", sdState)
	}
	st := byID["s-transcript"]
	_, _, _, stSurf, _ := st.Agent()
	stPrompt, stDir, _ := st.Prompt()
	if stSurf != SurfaceVSCode || stDir != "/repo/tr" || stPrompt != "from transcript" {
		t.Errorf("unexpected s-transcript session: %+v", st)
	}

	// Verify lowest-level filtering by surface and running state.
	runningOnly, errs := collect(t, c, agentsessions.Filter{Surfaces: []agentsessions.Surface{SurfaceVSCode}})
	if len(errs) != 0 || len(runningOnly) != 1 {
		t.Fatalf("unexpected filtered sessions: %+v errs=%+v", runningOnly, errs)
	}
	if _, id, _, _, _ := runningOnly[0].Agent(); id != "s-vscode" {
		t.Fatalf("unexpected filtered session id: %q", id)
	}
}

func collect(t *testing.T, c *Collector, f agentsessions.Filter) ([]agentsessions.Session, []agentsessions.SourceError) {
	t.Helper()
	snap, err := agentsessions.Collect(t.Context(), f, c)
	if err != nil {
		t.Fatal(err)
	}
	return snap.Sessions, snap.Errors
}

func TestSubscribe(t *testing.T) {
	dir := t.TempDir()
	setupClaudeTestFixture(t, dir)
	c, err := New(dir, localfs.WithDebounce(10*time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	alive := map[int]bool{101: true}
	var mu sync.Mutex
	c.isAliveFn = func(pid int, _ string) bool {
		mu.Lock()
		defer mu.Unlock()
		return alive[pid]
	}
	sub, err := c.Subscribe(t.Context(), agentsessions.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	next := func() agentsessions.Event {
		t.Helper()
		select {
		case ev := <-sub.C():
			return ev
		case <-time.After(5 * time.Second):
			t.Fatal("timed out")
		}
		return agentsessions.Event{}
	}
	if ev := next(); ev.Kind != agentsessions.Existing || agentsessions.KeyOf(ev.Session).ID != "s-vscode" {
		t.Fatalf("unexpected event: %v", ev)
	}
	if ev := next(); ev.Kind != agentsessions.Synced {
		t.Fatalf("unexpected event: %v", ev)
	}
	mu.Lock()
	alive[303] = true
	mu.Unlock()
	if err := os.WriteFile(filepath.Join(dir, "sessions", "303.json"), []byte(
		`{"pid":303,"sessionId":"s-new","cwd":"/repo/new","entrypoint":"cli","status":"idle"}`,
	), 0o600); err != nil {
		t.Fatal(err)
	}
	if ev := next(); ev.Kind != agentsessions.Added || agentsessions.KeyOf(ev.Session).ID != "s-new" {
		t.Fatalf("unexpected event: %v", ev)
	}

	// A filter that excludes the agent discovers nothing.
	none, err := c.Subscribe(t.Context(), agentsessions.Filter{Agents: []string{"other"}})
	if err != nil {
		t.Fatal(err)
	}
	if ev := <-none.C(); ev.Kind != agentsessions.Synced {
		t.Fatalf("unexpected event: %v", ev)
	}
	none.Close()
	if _, ok := <-none.C(); ok {
		t.Fatal("expected the subscription to end")
	}
}

func TestTranscriptContents(t *testing.T) {
	dir := t.TempDir()
	setupClaudeTestFixture(t, dir)
	c, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	c.isAliveFn = func(int, string) bool { return false }
	sessions, _ := collect(t, c, agentsessions.Filter{IncludeEnded: true})
	var texts []string
	for _, s := range sessions {
		if agentsessions.KeyOf(s).ID != "s-transcript" {
			if _, err := s.Contents().Page(t.Context(), agentsessions.Query{}); !errors.Is(err, agentsessions.ErrNoContents) {
				t.Errorf("%v: expected no contents: %v", agentsessions.KeyOf(s), err)
			}
			continue
		}
		for e, err := range agentsessions.Iterate(t.Context(), s.Contents(), agentsessions.Query{}) {
			if err != nil {
				t.Fatal(err)
			}
			texts = append(texts, e.Kind.String()+":"+e.Text)
		}
	}
	if want := []string{"prompt:from transcript"}; !slices.Equal(texts, want) {
		t.Errorf("got %v, want %v", texts, want)
	}
}

func TestDecodeTranscriptLine(t *testing.T) {
	for _, tc := range []struct {
		line string
		kind agentsessions.EntryKind
		text string
	}{
		{`{"type":"user","message":{"content":"hello"}}`, agentsessions.EntryPrompt, "hello"},
		{`{"type":"user","message":{"content":[{"type":"text","text":"a"},{"type":"text","text":"b"}]}}`, agentsessions.EntryPrompt, "a\nb"},
		{`{"type":"user","message":{"content":[{"type":"tool_result","content":"out"}]}}`, agentsessions.EntryToolResult, "out"},
		{`{"type":"user","message":{"content":[{"type":"tool_result","content":[{"type":"text","text":"out2"}]}]}}`, agentsessions.EntryToolResult, "out2"},
		{`{"type":"assistant","message":{"content":[{"type":"text","text":"answer"}]}}`, agentsessions.EntryResponse, "answer"},
		{`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash","input":{"command":"ls"}}]}}`, agentsessions.EntryToolCall, `Bash: {"command":"ls"}`},
		{`{"type":"assistant","message":{"content":[{"type":"thinking","thinking":"hmm"}]}}`, agentsessions.EntryThinking, "hmm"},
		{`{"type":"system","subtype":"informational","content":"compacted"}`, agentsessions.EntrySystem, "compacted"},
	} {
		e, err := DecodeTranscriptLine([]byte(tc.line))
		if err != nil {
			t.Errorf("%s: %v", tc.line, err)
			continue
		}
		if e.Kind != tc.kind || e.Text != tc.text {
			t.Errorf("%s: got %v %q, want %v %q", tc.line, e.Kind, e.Text, tc.kind, tc.text)
		}
	}
	e, err := DecodeTranscriptLine([]byte(`{"type":"user","timestamp":"2026-12-22T11:54:00Z","message":{"content":"x"}}`))
	if err != nil || !e.Time.Equal(time.Date(2026, 12, 22, 11, 54, 0, 0, time.UTC)) {
		t.Errorf("timestamp: %v %v", e.Time, err)
	}
	for _, line := range []string{
		`{"type":"api-request"}`,
		`{"type":"attachment","message":{"content":"x"}}`,
		`{"type":"user","message":{"content":[{"type":"tool_reference"}]}}`,
		`{"type":"assistant","message":{"content":[]}}`,
	} {
		if _, err := DecodeTranscriptLine([]byte(line)); !errors.Is(err, pagedlog.ErrSkip) {
			t.Errorf("%s: expected ErrSkip: %v", line, err)
		}
	}
	if _, err := DecodeTranscriptLine([]byte("not json")); err == nil || errors.Is(err, pagedlog.ErrSkip) {
		t.Errorf("expected a decoding error: %v", err)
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

func TestPruneTranscriptCache(t *testing.T) {
	dir := t.TempDir()
	proj := filepath.Join(dir, "projects", "p")
	if err := os.MkdirAll(proj, 0o750); err != nil {
		t.Fatal(err)
	}
	keep := filepath.Join(proj, "keep.jsonl")
	gone := filepath.Join(proj, "gone.jsonl")
	for _, p := range []string{keep, gone} {
		if err := os.WriteFile(p, []byte(`{"type":"user","message":{"content":"hi"}}`+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	c, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	c.isAliveFn = func(int, string) bool { return false }
	collect(t, c, agentsessions.Filter{IncludeEnded: true})
	if len(c.transcriptCache) != 2 {
		t.Fatalf("expected 2 cached transcripts, got %d", len(c.transcriptCache))
	}
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}
	collect(t, c, agentsessions.Filter{IncludeEnded: true})
	if _, ok := c.transcriptCache[gone]; ok || len(c.transcriptCache) != 1 {
		t.Fatalf("expected only %s cached, got %v", keep, c.transcriptCache)
	}
}

func TestMarshalOmitsZeroTimes(t *testing.T) {
	data, err := json.Marshal(Session{ID: "s", StateVal: agentsessions.StateBusy, StartedAt: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "endedAt") {
		t.Errorf("zero endedAt should be omitted: %s", data)
	}
	if !strings.Contains(string(data), "startedAt") {
		t.Errorf("non-zero startedAt should be present: %s", data)
	}
}
