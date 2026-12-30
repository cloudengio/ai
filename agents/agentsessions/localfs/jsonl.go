// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package localfs

import (
	"context"

	"cloudeng.io/logging/pagedlog"
)

// IncrementalJSONL reads the entries appended to a growing JSONL file
// since it was last read, decoding each line as a T. It starts again from
// the beginning of the file if the file is truncated, replaced or removed.
// It keeps the position it has read to and is not safe for concurrent use.
type IncrementalJSONL[T any] struct {
	reader *pagedlog.Reader[T]
	next   pagedlog.Cursor
}

// NewIncrementalJSONL creates an IncrementalJSONL for path.
func NewIncrementalJSONL[T any](path string) *IncrementalJSONL[T] {
	return &IncrementalJSONL[T]{
		reader: pagedlog.NewReader(pagedlog.JSONDecoder[T](), []string{path}),
	}
}

// Path returns the path of the JSONL file.
func (r *IncrementalJSONL[T]) Path() string {
	return r.reader.Files()[0]
}

// ReadAppended calls onEntry for each entry appended since the last call,
// in order. If the file has been truncated, replaced or removed since then,
// it first calls onReset, if not nil, and then calls onEntry for all of the
// file's entries. Lines that cannot be decoded are skipped, as is a last line
// that is not yet terminated by a newline, which is read once it is.
func (r *IncrementalJSONL[T]) ReadAppended(ctx context.Context, onReset func(), onEntry func(T)) error {
	for {
		page, err := r.reader.After(ctx, r.next, appendedPageSize)
		if err != nil {
			return err
		}
		if page.Reset && onReset != nil {
			onReset()
		}
		r.next = page.Next
		for _, e := range page.Entries {
			onEntry(e.Value)
		}
		if !page.HasMore {
			return nil
		}
	}
}

const (
	appendedPageSize = 1024
	latestPageSize   = 64
)

// MaxLineSize is the longest line that is decoded by LatestJSONL and,
// by default, by FileContents. Transcript lines can be large, e.g. a prompt
// with a pasted image.
const MaxLineSize = 32 << 20

// LatestJSONL decodes the lines of path as T and calls match on each, from
// newest to oldest, until match returns true. Lines that cannot be decoded,
// or that are longer than 32MiB, are skipped, as is a last line that is not
// yet terminated by a newline. A missing file is treated as empty.
func LatestJSONL[T any](ctx context.Context, path string, match func(T) bool) error {
	r := pagedlog.NewReader(pagedlog.JSONDecoder[T](), []string{path},
		pagedlog.WithMaxLineSize(MaxLineSize))
	page, err := r.Latest(ctx, latestPageSize)
	for {
		if err != nil {
			return err
		}
		for _, e := range page.Entries {
			if match(e.Value) {
				return nil
			}
		}
		if !page.HasMore {
			return nil
		}
		page, err = r.Before(ctx, page.Next, latestPageSize)
	}
}
