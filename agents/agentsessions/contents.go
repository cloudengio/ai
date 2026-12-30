// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package agentsessions

import (
	"context"
	"errors"
	"iter"
	"slices"
	"strings"
	"time"
)

// EntryKind identifies the kind of an Entry in a session's contents.
type EntryKind int

// Entry kinds.
const (
	EntryOther      EntryKind = iota // anything not covered below
	EntryPrompt                      // a prompt from the user
	EntryResponse                    // a response from the agent
	EntryThinking                    // the agent's reasoning
	EntryToolCall                    // a tool call made by the agent
	EntryToolResult                  // the result of a tool call
	EntrySystem                      // a system message or error
)

var entryKindNames = []string{"other", "prompt", "response", "thinking", "tool-call", "tool-result", "system"}

// String implements fmt.Stringer.
func (k EntryKind) String() string {
	if k < 0 || int(k) >= len(entryKindNames) {
		return entryKindNames[EntryOther]
	}
	return entryKindNames[k]
}

// MarshalText implements encoding.TextMarshaler.
func (k EntryKind) MarshalText() ([]byte, error) {
	return []byte(k.String()), nil
}

// UnmarshalText implements encoding.TextUnmarshaler. Unrecognised names are
// decoded as EntryOther.
func (k *EntryKind) UnmarshalText(text []byte) error {
	*k = EntryOther
	if i := slices.Index(entryKindNames, string(text)); i >= 0 {
		*k = EntryKind(i)
	}
	return nil
}

// Entry is a single item in a session's contents.
type Entry struct {
	Kind EntryKind `json:"kind"`
	Time time.Time `json:"time,omitzero"`
	Text string    `json:"text"`
}

// EntryFilter selects entries. The zero value selects all entries.
type EntryFilter struct {
	// Kinds, if not empty, selects only entries of these kinds.
	Kinds []EntryKind
	// Since and Until, if not zero, select only entries at or after Since
	// and before Until. Entries with no time are not selected by either.
	Since, Until time.Time
	// Contains, if not empty, selects only entries whose text contains it,
	// ignoring case.
	Contains string
}

// Matcher returns a function that reports whether an entry is selected by f.
func (f EntryFilter) Matcher() func(Entry) bool {
	contains := strings.ToLower(f.Contains)
	kinds := slices.Clone(f.Kinds)
	since, until := f.Since, f.Until
	return func(e Entry) bool {
		if len(kinds) > 0 && !slices.Contains(kinds, e.Kind) {
			return false
		}
		if !since.IsZero() && (e.Time.IsZero() || e.Time.Before(since)) {
			return false
		}
		if !until.IsZero() && (e.Time.IsZero() || !e.Time.Before(until)) {
			return false
		}
		return contains == "" || strings.Contains(strings.ToLower(e.Text), contains)
	}
}

// Direction is the direction in which contents are read.
type Direction int

const (
	// Backward reads newest entries first.
	Backward Direction = iota
	// Forward reads oldest entries first.
	Forward
)

// Position is an opaque position in a session's contents, as returned in
// EntryPage.Next. It is a string so that it can be handed to and returned by
// the clients of an API, as a page token for example; it is meaningful only
// to the Contents that returned it, which must not trust it. The empty
// Position refers to the newest end of the contents when reading backwards
// and to the oldest when reading forwards.
type Position string

// Query specifies a page of a session's contents.
type Query struct {
	Filter    EntryFilter
	Direction Direction
	// From is where to start reading, as returned in EntryPage.Next.
	From Position
	// Limit is the maximum number of entries to return; if not positive,
	// DefaultPageSize is used.
	Limit int
}

// DefaultPageSize is the number of entries returned when Query.Limit is not
// positive.
const DefaultPageSize = 100

// PageSize returns q.Limit, or DefaultPageSize if q.Limit is not positive.
func (q Query) PageSize() int {
	if q.Limit <= 0 {
		return DefaultPageSize
	}
	return q.Limit
}

// EntryPage is a page of a session's contents, in the order read.
type EntryPage struct {
	Entries []Entry `json:"entries"`
	// Next is where to continue reading from, in the same direction. When
	// reading forwards it may be set when HasMore is false, so that entries
	// added later can be read from it.
	Next Position `json:"next,omitempty"`
	// HasMore reports whether there may be more entries in the direction read.
	HasMore bool `json:"hasMore"`
	// Reset reports that the position read from no longer exists, e.g.
	// because the contents were rewritten, and that reading restarted from
	// the oldest entry.
	Reset bool `json:"reset,omitempty"`
}

// Contents provides paged access to a session's contents.
type Contents interface {
	// Page returns the page of entries specified by q.
	Page(ctx context.Context, q Query) (EntryPage, error)
}

// ErrNoContents is returned by Contents for sessions whose contents are not
// available.
var ErrNoContents = errors.New("agentsessions: session contents are not available")

// NoContents is a Contents for sessions whose contents are not available:
// its Page returns ErrNoContents.
type NoContents struct{}

// Page implements Contents.
func (NoContents) Page(context.Context, Query) (EntryPage, error) {
	return EntryPage{}, ErrNoContents
}

// Iterate returns an iterator over all of the entries of c selected by
// q.Filter, in the direction q.Direction, starting at q.From and reading
// q.Limit entries at a time. It stops at the first error, which it yields.
func Iterate(ctx context.Context, c Contents, q Query) iter.Seq2[Entry, error] {
	return func(yield func(Entry, error) bool) {
		for {
			page, err := c.Page(ctx, q)
			if err != nil {
				yield(Entry{}, err)
				return
			}
			for _, e := range page.Entries {
				if !yield(e, nil) {
					return
				}
			}
			if !page.HasMore || page.Next == q.From {
				return
			}
			q.From = page.Next
		}
	}
}
