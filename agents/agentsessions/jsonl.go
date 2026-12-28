// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package agentsessions

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"strings"
	"time"
)

// IncrementalJSONL reads appended lines from a growing JSONL file, resetting
// to offset 0 if the file shrinks (truncation or replacement).
type IncrementalJSONL struct {
	path   string
	offset int64
}

// NewIncrementalJSONL creates an IncrementalJSONL reader for path.
func NewIncrementalJSONL(path string) *IncrementalJSONL {
	return &IncrementalJSONL{path: path}
}

// Path returns the path of the JSONL file.
func (r *IncrementalJSONL) Path() string {
	return r.path
}

// ReadAppended reads newly appended non-empty lines since the last call, invoking
// onReset if the file was truncated or removed.
func (r *IncrementalJSONL) ReadAppended(onReset func(), onLine func([]byte)) error {
	f, hasNew, err := r.openAtOffset(onReset)
	if err != nil || !hasNew {
		return err
	}
	defer func() { _ = f.Close() }()

	br := bufio.NewReader(f)
	for {
		line, err := br.ReadBytes('\n')
		if len(line) > 0 && line[len(line)-1] == '\n' {
			r.offset += int64(len(line))
			if trimmed := bytes.TrimSpace(line); len(trimmed) > 0 {
				onLine(trimmed)
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
	}
}

func (r *IncrementalJSONL) openAtOffset(onReset func()) (*os.File, bool, error) {
	f, err := os.Open(r.path) //#nosec G304 -- reading local agent history file
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			r.reset(onReset)
			return nil, false, nil
		}
		return nil, false, err
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, false, err
	}
	if info.Size() < r.offset {
		r.reset(onReset)
	}
	if info.Size() == r.offset {
		_ = f.Close()
		return nil, false, nil
	}
	if _, err := f.Seek(r.offset, io.SeekStart); err != nil {
		_ = f.Close()
		return nil, false, err
	}
	return f, true, nil
}

func (r *IncrementalJSONL) reset(onReset func()) {
	if r.offset != 0 {
		r.offset = 0
		if onReset != nil {
			onReset()
		}
	}
}

// TailJSONLReverse reads path backwards in chunks from EOF, calling match on
// each non-empty line from newest to oldest until match returns true.
func TailJSONLReverse(path string, match func(line []byte) bool) error {
	f, err := os.Open(path) //#nosec G304 -- reading local agent transcript
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()

	info, err := f.Stat()
	if err != nil {
		return err
	}
	pos := info.Size()
	if pos == 0 {
		return nil
	}

	const chunkSize int64 = 32 * 1024
	chunkBuf := make([]byte, chunkSize)
	var carry []byte

	for pos > 0 {
		readSize := min(pos, chunkSize)
		pos -= readSize
		buf := chunkBuf[:readSize]
		if _, err := f.ReadAt(buf, pos); err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		if len(carry) > 0 {
			buf = append(buf, carry...)
		}
		lines := bytes.Split(buf, []byte{'\n'})
		if pos > 0 {
			carry = slicesCloneBytes(lines[0])
			lines = lines[1:]
		} else {
			carry = nil
		}
		for i := len(lines) - 1; i >= 0; i-- {
			trimmed := bytes.TrimSpace(lines[i])
			if len(trimmed) == 0 {
				continue
			}
			if match(trimmed) {
				return nil
			}
		}
	}
	return nil
}

func slicesCloneBytes(b []byte) []byte {
	if len(b) == 0 {
		return nil
	}
	out := make([]byte, len(b))
	copy(out, b)
	return out
}

// TruncateRunes truncates s to at most maxLen runes, appending an ellipsis if
// truncated.
func TruncateRunes(s string, maxLen int) string {
	if maxLen <= 0 {
		return s
	}
	r := []rune(s)
	if len(r) <= maxLen {
		return s
	}
	if maxLen <= 1 {
		return "…"
	}
	return string(r[:maxLen-1]) + "…"
}

// EarliestTime returns the earlier of a and b, ignoring zero times.
func EarliestTime(a, b time.Time) time.Time {
	if a.IsZero() {
		return b
	}
	if b.IsZero() || a.Before(b) {
		return a
	}
	return b
}

// LatestTime returns the later of a and b, ignoring zero times.
func LatestTime(a, b time.Time) time.Time {
	if a.IsZero() {
		return b
	}
	if b.IsZero() || a.After(b) {
		return a
	}
	return b
}

// NormalizeSpaces collapses runs of whitespace into single spaces.
func NormalizeSpaces(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
