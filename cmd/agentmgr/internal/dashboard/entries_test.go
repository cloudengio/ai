// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package dashboard

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"cloudeng.io/ai/agents/agentsessions"
	"cloudeng.io/ai/agents/agentsessions/claude"
)

func TestEntries(t *testing.T) {
	transcript := filepath.Join(t.TempDir(), "s1.jsonl")
	lines := `{"type":"user","timestamp":"2026-12-22T10:00:00Z","message":{"content":"first prompt"}}` + "\n" +
		`{"type":"assistant","timestamp":"2026-12-22T10:00:01Z","message":{"content":[{"type":"text","text":"first answer"}]}}` + "\n" +
		`{"type":"user","timestamp":"2026-12-22T10:01:00Z","message":{"content":"second prompt"}}` + "\n"
	if err := os.WriteFile(transcript, []byte(lines), 0o600); err != nil {
		t.Fatal(err)
	}
	ws := NewWebServer()
	ws.Publish(Snapshot{Sessions: []Session{
		claude.Session{ID: "s1", StateVal: StateIdle, Transcript: transcript},
		claude.Session{ID: "s2", StateVal: StateIdle},
	}})
	srv := httptest.NewServer(ws.Handler())
	defer srv.Close()

	get := func(path string, status int) agentsessions.EntryPage { return getEntries(t, srv.URL+path, status) }

	page := get("/api/sessions/claude/s1/entries?limit=2", http.StatusOK)
	if got, want := texts(page), []string{"second prompt", "first answer"}; !slices.Equal(got, want) || !page.HasMore {
		t.Fatalf("first page: %v %v", got, page.HasMore)
	}
	page = get("/api/sessions/claude/s1/entries?limit=2&from="+string(page.Next), http.StatusOK)
	if got, want := texts(page), []string{"first prompt"}; !slices.Equal(got, want) || page.HasMore {
		t.Fatalf("second page: %v %v", got, page.HasMore)
	}
	page = get("/api/sessions/claude/s1/entries?dir=forward&kinds=prompt&since=2026-12-22T10:00:30Z", http.StatusOK)
	if got, want := texts(page), []string{"second prompt"}; !slices.Equal(got, want) {
		t.Fatalf("filtered: %v", got)
	}
	page = get("/api/sessions/claude/s1/entries?contains=ANSWER&until=2026-12-22T10:00:30Z", http.StatusOK)
	if got, want := texts(page), []string{"first answer"}; !slices.Equal(got, want) || page.Entries[0].Kind != agentsessions.EntryResponse || !page.Entries[0].Time.Equal(time.Date(2026, 12, 22, 10, 0, 1, 0, time.UTC)) {
		t.Fatalf("contains: %+v", page)
	}

	get("/api/sessions/claude/missing/entries", http.StatusNotFound)
	get("/api/sessions/claude/s2/entries", http.StatusNotFound)
	for _, q := range []string{"dir=sideways", "limit=0", "limit=x", "since=yesterday", "from=!!", "kinds=bogus"} {
		get("/api/sessions/claude/s1/entries?"+q, http.StatusBadRequest)
	}
}

func getEntries(t *testing.T, url string, wantStatus int) agentsessions.EntryPage {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req) //#nosec G107,G704 -- test server URL
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != wantStatus {
		t.Fatalf("%v: status %v, want %v", url, resp.StatusCode, wantStatus)
	}
	var page agentsessions.EntryPage
	if wantStatus == http.StatusOK {
		if err := json.NewDecoder(resp.Body).Decode(&page); err != nil {
			t.Fatal(err)
		}
	}
	return page
}

func texts(p agentsessions.EntryPage) []string {
	var out []string
	for _, e := range p.Entries {
		out = append(out, e.Text)
	}
	return out
}
