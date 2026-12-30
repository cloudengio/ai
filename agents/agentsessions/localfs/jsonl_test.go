// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package localfs_test

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"cloudeng.io/ai/agents/agentsessions/localfs"
)

func appendFile(t *testing.T, path, data string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(data); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

type line struct {
	S string `json:"s"`
}

func jsonl(vals ...string) string {
	var sb strings.Builder
	for _, v := range vals {
		fmt.Fprintf(&sb, "{\"s\":%q}\n", v)
	}
	return sb.String()
}

// incrementalReader returns a function that reads the entries appended to
// path since it was last called, and a count of the resets seen.
func incrementalReader(t *testing.T, path string) (func() []string, *int) {
	r := localfs.NewIncrementalJSONL[line](path)
	if r.Path() != path {
		t.Errorf("Path: %v", r.Path())
	}
	resets := new(int)
	return func() []string {
		t.Helper()
		var lines []string
		if err := r.ReadAppended(t.Context(), func() { *resets++ }, func(l line) {
			lines = append(lines, l.S)
		}); err != nil {
			t.Fatal(err)
		}
		return lines
	}, resets
}

func TestIncrementalJSONL(t *testing.T) {
	path := filepath.Join(t.TempDir(), "h.jsonl")
	read, resets := incrementalReader(t, path)

	// Missing file: no lines, no reset.
	if got := read(); len(got) != 0 || *resets != 0 {
		t.Fatalf("missing file: lines %v, resets %d", got, *resets)
	}

	// Complete lines are returned, blank and undecodable lines skipped, and a
	// partial trailing line is held back until it is terminated.
	appendFile(t, path, jsonl("a")+"\n  \nnot json\n"+jsonl("b")+`{"s":"part`)
	if got, want := read(), []string{"a", "b"}; !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	appendFile(t, path, `ial"}`+"\n"+jsonl("c"))
	if got, want := read(), []string{"partial", "c"}; !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}

	// No new data: nothing returned.
	if got := read(); len(got) != 0 {
		t.Fatalf("unexpected lines after no-op read: %v", got)
	}

	// More entries than fit in one page are all returned.
	many := make([]string, 3000)
	for i := range many {
		many[i] = fmt.Sprint(i)
	}
	appendFile(t, path, jsonl(many...))
	if got := read(); !slices.Equal(got, many) || *resets != 0 {
		t.Fatalf("got %d lines, want %d, resets %d", len(got), len(many), *resets)
	}
}

func TestIncrementalJSONLReset(t *testing.T) {
	path := filepath.Join(t.TempDir(), "h.jsonl")
	read, resets := incrementalReader(t, path)
	appendFile(t, path, jsonl("a", "b", "c"))
	read()

	// Truncation resets and rereads from the start.
	if err := os.WriteFile(path, []byte(jsonl("x")), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := read(); *resets != 1 || !slices.Equal(got, []string{"x"}) {
		t.Fatalf("after truncate: resets %d, lines %v", *resets, got)
	}

	// Replacement by a new file resets and reads the new file.
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(jsonl("y", "z")), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, path); err != nil {
		t.Fatal(err)
	}
	if got := read(); *resets != 2 || !slices.Equal(got, []string{"y", "z"}) {
		t.Fatalf("after replace: resets %d, lines %v", *resets, got)
	}

	// Removal resets.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if read(); *resets != 3 {
		t.Fatalf("after remove: resets %d", *resets)
	}
}

func TestLatestJSONL(t *testing.T) {
	dir := t.TempDir()
	// Lines longer than the 32KiB chunk size, and lines straddling chunk
	// boundaries, must be reassembled intact.
	var want []string
	var buf bytes.Buffer
	for i, n := range []int{10, 40 << 10, 5, 70 << 10, 32<<10 - 1, 1} {
		v := fmt.Sprintf("%d:%s", i, strings.Repeat("x", n))
		want = append(want, v)
		buf.WriteString(jsonl(v))
		buf.WriteString("\n")
	}
	// More lines than fit in one page.
	for i := range 200 {
		v := fmt.Sprintf("short-%d", i)
		want = append(want, v)
		buf.WriteString(jsonl(v))
	}
	path := filepath.Join(dir, "t.jsonl")
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	var got []string
	if err := localfs.LatestJSONL(t.Context(), path, func(l line) bool {
		got = append(got, l.S)
		return false
	}); err != nil {
		t.Fatal(err)
	}
	slices.Reverse(got)
	if !slices.Equal(got, want) {
		t.Fatalf("got %d lines, want %d (or contents differ)", len(got), len(want))
	}

	// Stops at the first (newest) match.
	calls := 0
	if err := localfs.LatestJSONL(t.Context(), path, func(l line) bool {
		calls++
		return strings.HasPrefix(l.S, "3:")
	}); err != nil {
		t.Fatal(err)
	}
	if calls != 203 {
		t.Fatalf("expected 203 calls before match, got %d", calls)
	}

	// Empty and missing files are empty.
	empty := filepath.Join(dir, "empty.jsonl")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{empty, filepath.Join(dir, "missing")} {
		if err := localfs.LatestJSONL(t.Context(), p, func(line) bool { t.Fatal("unexpected call"); return false }); err != nil {
			t.Fatal(err)
		}
	}
}
