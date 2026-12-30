// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package localfs

import (
	"context"
	"os"
	"time"

	"cloudeng.io/ai/agents/agentsessions"
	"github.com/fsnotify/fsnotify"
)

// DiscoverFunc returns all of an agent's sessions, unfiltered, and any errors
// encountered in discovering them.
type DiscoverFunc func(ctx context.Context) ([]agentsessions.Session, []agentsessions.SourceError)

// Option configures a Monitor.
type Option func(*options)

type options struct {
	debounce       time.Duration
	rescanInterval time.Duration
	capacity       int
}

// WithDebounce sets how long a Monitor waits for file system events to stop
// before it rediscovers sessions (default 250ms).
func WithDebounce(d time.Duration) Option {
	return func(o *options) {
		if d > 0 {
			o.debounce = d
		}
	}
}

// WithRescanInterval sets how often a Monitor rediscovers sessions in the
// absence of file system events (default 30s).
func WithRescanInterval(d time.Duration) Option {
	return func(o *options) {
		if d > 0 {
			o.rescanInterval = d
		}
	}
}

// WithCapacity sets the number of changes buffered for each subscription,
// see agentsessions.Publisher.Subscribe.
func WithCapacity(n int) Option {
	return func(o *options) {
		o.capacity = n
	}
}

// Monitor implements agentsessions.Collector's Subscribe and Close for an
// agent whose sessions are recorded in local files. It discovers sessions,
// by calling a DiscoverFunc, only while it has subscribers: when it gains
// its first, it discovers the existing sessions before sending them, and
// then watches the files and directories returned by a paths function,
// rediscovering sessions when they change and periodically, until it loses
// its last subscriber. Discovery is never run concurrently.
type Monitor struct {
	pub      *agentsessions.Publisher
	discover DiscoverFunc
	paths    func() []string
	opts     options
	cancel   context.CancelFunc
	done     chan struct{}
}

// NewMonitor returns a Monitor that calls discover to discover sessions and
// watches the paths returned by paths, which is called before each
// discovery so that paths that have been created since are watched.
func NewMonitor(discover DiscoverFunc, paths func() []string, opts ...Option) *Monitor {
	m := &Monitor{
		discover: discover,
		paths:    paths,
		opts: options{
			debounce:       250 * time.Millisecond,
			rescanInterval: 30 * time.Second,
		},
	}
	for _, opt := range opts {
		opt(&m.opts)
	}
	m.pub = agentsessions.NewPublisher(agentsessions.WithActivation(m.start, m.stop))
	return m
}

// Subscribe implements agentsessions.Collector.
func (m *Monitor) Subscribe(ctx context.Context, f agentsessions.Filter) (agentsessions.Subscription, error) {
	return m.pub.Subscribe(ctx, f, m.opts.capacity)
}

// Close implements agentsessions.Collector.
func (m *Monitor) Close() error {
	return m.pub.Close()
}

func (m *Monitor) sync(ctx context.Context) {
	sessions, errs := m.discover(ctx)
	m.pub.Sync(sessions, errs)
}

// start is called by the Publisher, serialized with stop, when it gains its
// first subscriber.
func (m *Monitor) start(ctx context.Context) error {
	// Watch before discovering so that no change made after discovery is
	// missed. Without a watcher, sessions are rediscovered only
	// periodically.
	fw, err := fsnotify.NewWatcher()
	if err == nil {
		m.addWatches(fw)
	} else {
		fw = nil
	}
	m.sync(ctx)
	ctx, m.cancel = context.WithCancel(context.WithoutCancel(ctx))
	m.done = make(chan struct{})
	go m.watch(ctx, fw, m.done)
	return nil
}

// stop is called by the Publisher when it loses its last subscriber.
func (m *Monitor) stop() {
	m.cancel()
	<-m.done
}

func (m *Monitor) watch(ctx context.Context, fw *fsnotify.Watcher, done chan struct{}) {
	defer close(done)
	var events <-chan fsnotify.Event
	var errCh <-chan error
	if fw != nil {
		defer func() { _ = fw.Close() }()
		events, errCh = fw.Events, fw.Errors
	}
	timer := time.NewTimer(m.opts.debounce)
	timer.Stop()
	defer timer.Stop()
	rescan := time.NewTicker(m.opts.rescanInterval)
	defer rescan.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-events:
			if !ok {
				events = nil
				continue
			}
			watchCreatedDir(fw, ev)
			timer.Reset(m.opts.debounce)
			continue
		case err, ok := <-errCh:
			if !ok {
				errCh = nil
				continue
			}
			if err != nil {
				// Rediscover on overflow or error rather than stopping.
				timer.Reset(m.opts.debounce)
			}
			continue
		case <-timer.C:
		case <-rescan.C:
		}
		if fw != nil {
			m.addWatches(fw)
		}
		m.sync(ctx)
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

func (m *Monitor) addWatches(fw *fsnotify.Watcher) {
	for _, p := range m.paths() {
		if _, err := os.Stat(p); err == nil {
			_ = fw.Add(p)
		}
	}
}
