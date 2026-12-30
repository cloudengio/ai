// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package localfs

import (
	"context"
	"slices"

	"cloudeng.io/ai/agents/agentsessions"
	"cloudeng.io/logging/pagedlog"
)

// LineDecoder decodes a line of a session's transcript as an Entry. It
// returns pagedlog.ErrSkip for lines that are not entries, such as
// metadata. The line must not be retained.
type LineDecoder func(line []byte) (agentsessions.Entry, error)

// FileContents implements agentsessions.Contents for a session whose
// contents are recorded, one entry per line, in local files: a file and,
// optionally, its rotated predecessors, newest first. Its positions are
// encoded pagedlog cursors, which may be used by any process on the same
// host. It is safe for concurrent use.
type FileContents struct {
	files  []string
	decode LineDecoder
	opts   []pagedlog.Option
}

// NewFileContents returns a FileContents for files that decodes lines with
// decode. Lines longer than MaxLineSize are skipped, unless opts includes
// pagedlog.WithMaxLineSize.
func NewFileContents(files []string, decode LineDecoder, opts ...pagedlog.Option) *FileContents {
	return &FileContents{
		files:  slices.Clone(files),
		decode: decode,
		opts:   append([]pagedlog.Option{pagedlog.WithMaxLineSize(MaxLineSize)}, opts...),
	}
}

// Files returns the files that c reads.
func (c *FileContents) Files() []string {
	return slices.Clone(c.files)
}

// Page implements agentsessions.Contents. Lines that cannot be decoded are
// skipped. A q.From that is not a position returned by c is an error that
// wraps pagedlog.ErrInvalidCursor.
func (c *FileContents) Page(ctx context.Context, q agentsessions.Query) (agentsessions.EntryPage, error) {
	var from pagedlog.Cursor
	if err := from.UnmarshalText([]byte(q.From)); err != nil {
		return agentsessions.EntryPage{}, err
	}
	match := q.Filter.Matcher()
	r := pagedlog.NewReader(func(line []byte) (agentsessions.Entry, error) {
		e, err := c.decode(line)
		if err == nil && !match(e) {
			err = pagedlog.ErrSkip
		}
		return e, err
	}, c.files, c.opts...)
	var page pagedlog.Page[agentsessions.Entry]
	var err error
	switch {
	case q.Direction == agentsessions.Forward:
		page, err = r.After(ctx, from, q.PageSize())
	case from.IsZero():
		page, err = r.Latest(ctx, q.PageSize())
	default:
		page, err = r.Before(ctx, from, q.PageSize())
	}
	if err != nil {
		return agentsessions.EntryPage{}, err
	}
	next, err := page.Next.MarshalText()
	if err != nil {
		return agentsessions.EntryPage{}, err
	}
	out := agentsessions.EntryPage{
		Entries: make([]agentsessions.Entry, len(page.Entries)),
		Next:    agentsessions.Position(next),
		HasMore: page.HasMore,
		Reset:   page.Reset,
	}
	for i, e := range page.Entries {
		out.Entries[i] = e.Value
	}
	return out, nil
}
