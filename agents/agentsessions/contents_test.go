// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package agentsessions_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"testing"
	"time"

	"cloudeng.io/ai/agents/agentsessions"
)

// sliceContents is an in-memory Contents whose positions are indices.
type sliceContents []agentsessions.Entry

func (c sliceContents) Page(_ context.Context, q agentsessions.Query) (agentsessions.EntryPage, error) {
	match := q.Filter.Matcher()
	var page agentsessions.EntryPage
	i, step := len(c)-1, -1
	if q.Direction == agentsessions.Forward {
		i, step = 0, 1
	}
	if q.From != "" {
		n, err := strconv.Atoi(string(q.From))
		if err != nil {
			return page, err
		}
		i = n
	}
	for ; i >= 0 && i < len(c); i += step {
		if len(page.Entries) == q.PageSize() {
			page.HasMore = true
			page.Next = agentsessions.Position(strconv.Itoa(i))
			return page, nil
		}
		if match(c[i]) {
			page.Entries = append(page.Entries, c[i])
		}
	}
	return page, nil
}

func TestIterate(t *testing.T) {
	var c sliceContents
	for i := range 10 {
		kind := agentsessions.EntryPrompt
		if i%2 == 1 {
			kind = agentsessions.EntryResponse
		}
		c = append(c, agentsessions.Entry{Kind: kind, Time: t0.Add(time.Duration(i) * time.Minute), Text: "Entry " + strconv.Itoa(i)})
	}
	collect := func(q agentsessions.Query) []string {
		var out []string
		for e, err := range agentsessions.Iterate(t.Context(), c, q) {
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, e.Text)
		}
		return out
	}
	if got := collect(agentsessions.Query{Limit: 3}); len(got) != 10 || got[0] != "Entry 9" {
		t.Errorf("backward: %v", got)
	}
	if got := collect(agentsessions.Query{Direction: agentsessions.Forward, Limit: 4}); len(got) != 10 || got[0] != "Entry 0" {
		t.Errorf("forward: %v", got)
	}
	got := collect(agentsessions.Query{Limit: 2, Filter: agentsessions.EntryFilter{
		Kinds: []agentsessions.EntryKind{agentsessions.EntryResponse},
		Since: t0.Add(2 * time.Minute),
		Until: t0.Add(7 * time.Minute),
	}})
	if want := []string{"Entry 5", "Entry 3"}; !slices.Equal(got, want) {
		t.Errorf("filtered: got %v, want %v", got, want)
	}
	if got := collect(agentsessions.Query{Filter: agentsessions.EntryFilter{Contains: "ENTRY 4"}}); !slices.Equal(got, []string{"Entry 4"}) {
		t.Errorf("contains: %v", got)
	}

}

func TestIterateStopAndErrors(t *testing.T) {
	c := sliceContents{{Text: "a"}, {Text: "b"}}
	n := 0
	for _, err := range agentsessions.Iterate(t.Context(), c, agentsessions.Query{Limit: 1}) {
		if err != nil {
			t.Fatal(err)
		}
		n++
		break
	}
	if n != 1 {
		t.Errorf("stopping early: %v", n)
	}
	var errs []error
	for _, err := range agentsessions.Iterate(t.Context(), agentsessions.NoContents{}, agentsessions.Query{}) {
		errs = append(errs, err)
	}
	if len(errs) != 1 || !errors.Is(errs[0], agentsessions.ErrNoContents) {
		t.Errorf("NoContents: %v", errs)
	}
}

func TestEntryFilterNoTime(t *testing.T) {
	m := agentsessions.EntryFilter{Since: t0}.Matcher()
	if m(agentsessions.Entry{Text: "x"}) {
		t.Error("entry with no time matched Since")
	}
	if !(agentsessions.EntryFilter{}).Matcher()(agentsessions.Entry{}) {
		t.Error("zero filter did not match")
	}
}

func TestEntryKindText(t *testing.T) {
	for k := agentsessions.EntryOther; k <= agentsessions.EntrySystem; k++ {
		buf, err := json.Marshal(agentsessions.Entry{Kind: k})
		if err != nil {
			t.Fatal(err)
		}
		var e agentsessions.Entry
		if err := json.Unmarshal(buf, &e); err != nil || e.Kind != k {
			t.Errorf("%v: %s -> %v, %v", k, buf, e.Kind, err)
		}
	}
	var k agentsessions.EntryKind
	if err := k.UnmarshalText([]byte("bogus")); err != nil || k != agentsessions.EntryOther {
		t.Errorf("bogus: %v %v", k, err)
	}
	if got := agentsessions.EntryKind(99).String(); got != "other" {
		t.Errorf("String: %v", got)
	}
	if got := agentsessions.Removed.String(); got != "removed" {
		t.Errorf("EventKind.String: %v", got)
	}
	if got := agentsessions.EventKind(99).String(); got != "EventKind(99)" {
		t.Errorf("EventKind.String: %v", got)
	}
}
