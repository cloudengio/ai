// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package dashboard

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
)

// Scanner collects sessions from Claude and Antigravity and produces filtered
// Snapshots.
type Scanner struct {
	mu     sync.Mutex
	claude *ClaudeCollector
	agy    *AgyCollector
	filter Filter
}

// NewScanner creates a Scanner for the specified directories (defaulting to
// ~/.claude and ~/.gemini/antigravity-cli when empty).
func NewScanner(claudeDir string, agyDirs []string, filter Filter) (*Scanner, error) {
	c, err := NewClaudeCollector(claudeDir)
	if err != nil {
		return nil, err
	}
	a, err := NewAgyCollector(agyDirs...)
	if err != nil {
		return nil, err
	}
	return &Scanner{
		claude: c,
		agy:    a,
		filter: filter,
	}, nil
}

// Scan collects sessions from all configured sources and returns a Snapshot.
func (s *Scanner) Scan() Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now()
	var all []Session
	var errs []SourceError

	if len(s.filter.Agents) == 0 || slices.Contains(s.filter.Agents, AgentClaude) {
		cs, ce := s.claude.Collect()
		all = append(all, cs...)
		errs = append(errs, ce...)
	}
	if len(s.filter.Agents) == 0 || slices.Contains(s.filter.Agents, AgentAgy) {
		as, ae := s.agy.Collect()
		all = append(all, as...)
		errs = append(errs, ae...)
	}

	return Snapshot{
		GeneratedAt: now,
		Sessions:    FilterAndSort(all, s.filter, now),
		Errors:      errs,
	}
}

// Watch runs an fsnotify watcher (with 250ms debounce and a 30s periodic
// rescan) and invokes onChange whenever a new Snapshot is produced, until ctx
// is cancelled.
func (s *Scanner) Watch(ctx context.Context, onChange func(Snapshot)) error {
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return err
	}
	defer func() { _ = w.Close() }()

	s.addWatches(w)
	onChange(s.Scan())

	const debounce = 250 * time.Millisecond
	const rescanInterval = 30 * time.Second

	timer := time.NewTimer(debounce)
	stopAndDrainTimer(timer)
	defer timer.Stop()

	rescan := time.NewTicker(rescanInterval)
	defer rescan.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil
		case ev, ok := <-w.Events:
			if !ok {
				return nil
			}
			watchCreatedDir(w, ev)
			stopAndDrainTimer(timer)
			timer.Reset(debounce)
		case err, ok := <-w.Errors:
			if ok && err != nil {
				// Trigger a rescan on watcher overflow/error rather than terminating.
				timer.Reset(debounce)
			}
		case <-timer.C:
			s.addWatches(w)
			onChange(s.Scan())
		case <-rescan.C:
			s.addWatches(w)
			onChange(s.Scan())
		}
	}
}

func stopAndDrainTimer(t *time.Timer) {
	if !t.Stop() {
		select {
		case <-t.C:
		default:
		}
	}
}

func watchCreatedDir(w *fsnotify.Watcher, ev fsnotify.Event) {
	if !ev.Has(fsnotify.Create) {
		return
	}
	if info, err := os.Stat(ev.Name); err == nil && info.IsDir() {
		_ = w.Add(ev.Name)
	}
}

func (s *Scanner) addWatches(w *fsnotify.Watcher) {
	paths := []string{
		s.claude.baseDir,
		filepath.Join(s.claude.baseDir, "sessions"),
		filepath.Join(s.claude.baseDir, "history.jsonl"),
		filepath.Join(s.claude.baseDir, "projects"),
	}
	if entries, err := os.ReadDir(filepath.Join(s.claude.baseDir, "projects")); err == nil {
		for _, e := range entries {
			if e.IsDir() {
				paths = append(paths, filepath.Join(s.claude.baseDir, "projects", e.Name()))
			}
		}
	}
	for _, src := range s.agy.sources {
		paths = append(paths,
			src.dataDir,
			filepath.Join(src.dataDir, "history.jsonl"),
			filepath.Join(src.dataDir, "presence"),
		)
	}
	for _, p := range paths {
		if _, err := os.Stat(p); err == nil {
			_ = w.Add(p)
		}
	}
}
