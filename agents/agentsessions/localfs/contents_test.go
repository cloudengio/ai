// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package localfs_test

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"cloudeng.io/ai/agents/agentsessions"
	"cloudeng.io/ai/agents/agentsessions/localfs"
	"cloudeng.io/logging/pagedlog"
)

func decodeLine(line []byte) (agentsessions.Entry, error) {
	var l struct {
		K string `json:"k"`
		S string `json:"s"`
	}
	if err := json.Unmarshal(line, &l); err != nil {
		return agentsessions.Entry{}, err
	}
	var e agentsessions.Entry
	switch l.K {
	case "meta":
		return e, pagedlog.ErrSkip
	case "prompt":
		e.Kind = agentsessions.EntryPrompt
	default:
		e.Kind = agentsessions.EntryResponse
	}
	e.Text = l.S
	return e, nil
}

func TestFileContents(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.jsonl")
	appendFile(t, path, `{"k":"meta","s":"m"}`+"\n"+
		`{"k":"prompt","s":"p1"}`+"\n"+
		`{"k":"response","s":"r1"}`+"\n"+
		"not json\n"+
		`{"k":"prompt","s":"p2"}`+"\n"+
		`{"k":"response","s":"r2"}`+"\n")
	c := localfs.NewFileContents([]string{path}, decodeLine)
	if got := c.Files(); !slices.Equal(got, []string{path}) {
		t.Errorf("Files: %v", got)
	}
	read := func(q agentsessions.Query) []string {
		var out []string
		for _, e := range readAll(t, c, q) {
			out = append(out, e.Text)
		}
		return out
	}
	if got, want := read(agentsessions.Query{Limit: 1}), []string{"r2", "p2", "r1", "p1"}; !slices.Equal(got, want) {
		t.Errorf("backward: got %v, want %v", got, want)
	}
	if got, want := read(agentsessions.Query{Direction: agentsessions.Forward, Limit: 3}), []string{"p1", "r1", "p2", "r2"}; !slices.Equal(got, want) {
		t.Errorf("forward: got %v, want %v", got, want)
	}
	prompts := agentsessions.EntryFilter{Kinds: []agentsessions.EntryKind{agentsessions.EntryPrompt}}
	if got, want := read(agentsessions.Query{Filter: prompts}), []string{"p2", "p1"}; !slices.Equal(got, want) {
		t.Errorf("filtered: got %v, want %v", got, want)
	}

	// Reading forwards from the end, then continuing once more is appended.
	page, err := c.Page(t.Context(), agentsessions.Query{Direction: agentsessions.Forward})
	if err != nil || page.HasMore || page.Next == "" || len(page.Entries) != 4 {
		t.Fatalf("forward page: %+v, %v", page, err)
	}
	appendFile(t, path, `{"k":"prompt","s":"p3"}`+"\n")
	page, err = c.Page(t.Context(), agentsessions.Query{Direction: agentsessions.Forward, From: page.Next})
	if err != nil || len(page.Entries) != 1 || page.Entries[0].Text != "p3" {
		t.Fatalf("appended page: %+v, %v", page, err)
	}

	if _, err := c.Page(t.Context(), agentsessions.Query{From: "!!"}); !errors.Is(err, pagedlog.ErrInvalidCursor) {
		t.Errorf("invalid position: %v", err)
	}

	missing := localfs.NewFileContents([]string{filepath.Join(t.TempDir(), "missing")}, decodeLine)
	if got := len(readAll(t, missing, agentsessions.Query{})); got != 0 {
		t.Errorf("missing file: %v entries", got)
	}
}

func readAll(t *testing.T, c agentsessions.Contents, q agentsessions.Query) []agentsessions.Entry {
	t.Helper()
	var out []agentsessions.Entry
	for e, err := range agentsessions.Iterate(t.Context(), c, q) {
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, e)
	}
	return out
}
