// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package agentsessions

import (
	"context"
	"iter"
	"os"
	"slices"
	"sync"
	"time"

	"cloudeng.io/algo/container/stream"
	"github.com/fsnotify/fsnotify"
)

// Collector discovers and describes sessions for a single AI coding agent.
type Collector interface {
	// Name returns the CLI/config identifier for the agent.
	Name() string
	// Surfaces returns the surfaces that this collector can collect over.
	Surfaces() []Surface
	// Collect scans the agent's state, applying f at the lowest possible level,
	// and returns matching sessions and any per-source errors.
	Collect(f Filter) ([]Session, []SourceError)
	// WatchPaths returns filesystem paths to watch for changes to this agent's
	// session state.
	WatchPaths() []string
}

// Scanner collects sessions from a set of Collectors using stream.Scanner.
type Scanner struct {
	*stream.Scanner[Snapshot]
	mu         sync.Mutex
	collectors []Collector
	filter     Filter
}

// NewScanner creates a Scanner for the given filter and collectors.
func NewScanner(filter Filter, collectors ...Collector) *Scanner {
	s := &Scanner{
		collectors: slices.Clone(collectors),
		filter:     filter,
	}
	var done bool
	s.Scanner = stream.NewScanner(
		stream.PopNFrom(func(_ context.Context) (Snapshot, bool, error) {
			if done {
				return Snapshot{}, true, nil
			}
			done = true
			return s.collect(), false, nil
		}),
		stream.WithBatchSize(1),
	)
	return s
}

func (s *Scanner) collect() Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now()
	var all []Session
	var errs []SourceError

	for _, c := range s.collectors {
		if len(s.filter.Agents) > 0 && !slices.Contains(s.filter.Agents, c.Name()) {
			continue
		}
		if len(s.filter.Surfaces) > 0 && !hasAnySurface(c.Surfaces(), s.filter.Surfaces) {
			continue
		}
		cs, ce := c.Collect(s.filter)
		all = append(all, cs...)
		errs = append(errs, ce...)
	}

	SortSessions(all)
	return Snapshot{
		GeneratedAt: now,
		Sessions:    all,
		Errors:      errs,
	}
}

func hasAnySurface(supported, wanted []Surface) bool {
	for _, s := range supported {
		if slices.Contains(wanted, s) {
			return true
		}
	}
	return false
}

// WatchOption configures a Watcher.
type WatchOption func(*watchOptions)

type watchOptions struct {
	debounce       time.Duration
	rescanInterval time.Duration
}

// WithDebounce sets the filesystem event debounce duration (default 250ms).
func WithDebounce(d time.Duration) WatchOption {
	return func(o *watchOptions) {
		if d > 0 {
			o.debounce = d
		}
	}
}

// WithRescanInterval sets the periodic rescan interval (default 30s).
func WithRescanInterval(d time.Duration) WatchOption {
	return func(o *watchOptions) {
		if d > 0 {
			o.rescanInterval = d
		}
	}
}

// Watcher watches collector paths for filesystem changes and yields updated
// Snapshots via an iterator.
type Watcher struct {
	scanner *Scanner
	opts    watchOptions

	mu  sync.Mutex
	err error
}

// NewWatcher creates a Watcher for scanner configured with opts.
func NewWatcher(scanner *Scanner, opts ...WatchOption) *Watcher {
	wo := watchOptions{
		debounce:       250 * time.Millisecond,
		rescanInterval: 30 * time.Second,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&wo)
		}
	}
	return &Watcher{
		scanner: scanner,
		opts:    wo,
	}
}

// Err returns any error encountered during the most recent Watch call.
func (w *Watcher) Err() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.err
}

func (w *Watcher) setErr(err error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.err = err
}

// Watch yields an initial Snapshot and then yields a new Snapshot whenever
// watched files change or the rescan interval elapses, until ctx is cancelled
// or the caller stops iterating.
func (w *Watcher) Watch(ctx context.Context) iter.Seq[Snapshot] {
	return func(yield func(Snapshot) bool) {
		w.setErr(nil)
		fw, err := fsnotify.NewWatcher()
		if err != nil {
			w.setErr(err)
			return
		}
		defer func() { _ = fw.Close() }()

		w.addWatches(fw)
		timer := time.NewTimer(w.opts.debounce)
		stopAndDrainTimer(timer)
		defer timer.Stop()

		rescan := time.NewTicker(w.opts.rescanInterval)
		defer rescan.Stop()

		initial := true
		pop := stream.PopNFrom(func(ctx context.Context) (Snapshot, bool, error) {
			if initial {
				initial = false
				return w.scanner.collect(), false, nil
			}
			return w.waitNext(ctx, fw, timer, rescan)
		})

		for snap, err := range stream.Iter(ctx, pop, stream.WithBatchSize(1)) {
			if err != nil {
				w.setErr(err)
				return
			}
			if !yield(snap) {
				return
			}
		}
	}
}

func (w *Watcher) waitNext(ctx context.Context, fw *fsnotify.Watcher, timer *time.Timer, rescan *time.Ticker) (Snapshot, bool, error) {
	for {
		select {
		case <-ctx.Done():
			return Snapshot{}, true, nil
		case ev, ok := <-fw.Events:
			if !ok {
				return Snapshot{}, true, nil
			}
			watchCreatedDir(fw, ev)
			stopAndDrainTimer(timer)
			timer.Reset(w.opts.debounce)
		case err, ok := <-fw.Errors:
			if ok && err != nil {
				// Trigger a rescan on watcher overflow/error rather than terminating.
				timer.Reset(w.opts.debounce)
			}
		case <-timer.C:
			w.addWatches(fw)
			return w.scanner.collect(), false, nil
		case <-rescan.C:
			w.addWatches(fw)
			return w.scanner.collect(), false, nil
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

func (w *Watcher) addWatches(fw *fsnotify.Watcher) {
	for _, c := range w.scanner.collectors {
		for _, p := range c.WatchPaths() {
			if _, err := os.Stat(p); err == nil {
				_ = fw.Add(p)
			}
		}
	}
}
