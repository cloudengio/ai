// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package agentsessions

import (
	"context"
	"errors"
	"maps"
	"slices"
	"sync"
	"time"
)

// Merge subscribes to each of cs with f and returns a Subscription that
// combines their events: it sends a single Synced event once every
// collector has sent its first, and its Errors events carry the errors of
// all of the collectors. A collector's subscription that ends before it has
// sent Synced is treated as having done so. Its Dropped is the sum of theirs. It ends when all
// of the collectors' subscriptions have ended, or when ctx is cancelled or
// it is closed, which closes them.
func Merge(ctx context.Context, f Filter, cs ...Collector) (Subscription, error) {
	subs := make([]Subscription, 0, len(cs))
	for _, c := range cs {
		s, err := c.Subscribe(ctx, f)
		if err != nil {
			for _, s := range subs {
				s.Close()
			}
			return nil, err
		}
		subs = append(subs, s)
	}
	ctx, cancel := context.WithCancel(ctx)
	m := &merged{
		subs:   subs,
		cancel: cancel,
		out:    make(chan Event),
		exited: make(chan struct{}),
	}
	go m.run(ctx)
	return m, nil
}

type merged struct {
	subs   []Subscription
	cancel context.CancelFunc
	out    chan Event
	exited chan struct{}
}

type taggedEvent struct {
	idx   int
	ev    Event
	ended bool
}

func (m *merged) C() <-chan Event { return m.out }

func (m *merged) Dropped() uint64 {
	var n uint64
	for _, s := range m.subs {
		n += s.Dropped()
	}
	return n
}

func (m *merged) Close() {
	m.cancel()
	<-m.exited
}

func (m *merged) run(ctx context.Context) {
	in := make(chan taggedEvent)
	var wg sync.WaitGroup
	for i, s := range m.subs {
		wg.Go(func() {
			forward(ctx, i, s, in)
		})
	}
	defer func() {
		m.cancel()
		for _, s := range m.subs {
			s.Close()
		}
		wg.Wait()
		close(m.out)
		close(m.exited)
	}()
	ms := newMergeState(len(m.subs))
	if ms.n == 0 && !m.send(ctx, Event{Kind: Synced}) {
		return
	}
	for ms.nended < ms.n {
		var te taggedEvent
		select {
		case <-ctx.Done():
			return
		case te = <-in:
		}
		if ev, ok := ms.handle(te); ok && !m.send(ctx, ev) {
			return
		}
	}
}

// mergeState tracks the progress of the subscriptions being merged.
type mergeState struct {
	n, nsynced, nended int
	synced             []bool
	errs               [][]SourceError
}

func newMergeState(n int) *mergeState {
	return &mergeState{n: n, synced: make([]bool, n), errs: make([][]SourceError, n)}
}

// handle returns the event, if any, to send for te.
func (ms *mergeState) handle(te taggedEvent) (Event, bool) {
	if te.ended {
		// A subscription that ends before it has synced never will.
		ms.nended++
		return ms.markSynced(te.idx, true)
	}
	switch te.ev.Kind {
	case Synced:
		return ms.markSynced(te.idx, false)
	case Errors:
		ms.errs[te.idx] = te.ev.Errors
		return Event{Kind: Errors, Errors: slices.Concat(ms.errs...)}, true
	}
	return te.ev, true
}

// markSynced records that subscription idx has synced, or ended, and
// reports whether to send a Synced event: once all have synced, and then
// for every subsequent Synced event, which follows a resynchronization.
func (ms *mergeState) markSynced(idx int, ended bool) (Event, bool) {
	if ms.nsynced == ms.n {
		return Event{Kind: Synced}, !ended
	}
	if !ms.synced[idx] {
		ms.synced[idx] = true
		ms.nsynced++
	}
	return Event{Kind: Synced}, ms.nsynced == ms.n
}

func forward(ctx context.Context, idx int, s Subscription, in chan<- taggedEvent) {
	for ev := range s.C() {
		select {
		case in <- taggedEvent{idx: idx, ev: ev}:
		case <-ctx.Done():
			return
		}
	}
	select {
	case in <- taggedEvent{idx: idx, ended: true}:
	case <-ctx.Done():
	}
}

func (m *merged) send(ctx context.Context, ev Event) bool {
	select {
	case m.out <- ev:
		return true
	case <-ctx.Done():
		return false
	}
}

// Tracker maintains the set of sessions, and errors, described by the
// events sent to a Subscription. It is not safe for concurrent use.
type Tracker struct {
	sessions map[Key]Session
	errs     []SourceError
	synced   bool
}

// NewTracker returns a new, empty Tracker.
func NewTracker() *Tracker {
	return &Tracker{sessions: map[Key]Session{}}
}

// Apply updates t with ev.
func (t *Tracker) Apply(ev Event) {
	switch ev.Kind {
	case Existing, Added, Changed, Ended:
		t.sessions[KeyOf(ev.Session)] = ev.Session
	case Removed:
		delete(t.sessions, KeyOf(ev.Session))
	case Errors:
		t.errs = ev.Errors
	case Synced:
		t.synced = true
	}
}

// Synced reports whether a Synced event has been applied.
func (t *Tracker) Synced() bool { return t.synced }

// Len returns the number of sessions held by t.
func (t *Tracker) Len() int { return len(t.sessions) }

// Snapshot returns the sessions held by t, sorted by SortSessions, and its
// errors.
func (t *Tracker) Snapshot(now time.Time) Snapshot {
	sessions := slices.Collect(maps.Values(t.sessions))
	SortSessions(sessions)
	return Snapshot{
		GeneratedAt: now,
		Sessions:    sessions,
		Errors:      slices.Clone(t.errs),
	}
}

// Collect returns a Snapshot of the sessions of cs that match f, as of when
// each has sent its existing sessions.
func Collect(ctx context.Context, f Filter, cs ...Collector) (Snapshot, error) {
	sub, err := Merge(ctx, f, cs...)
	if err != nil {
		return Snapshot{}, err
	}
	defer sub.Close()
	t := NewTracker()
	for ev := range sub.C() {
		t.Apply(ev)
		if t.Synced() {
			break
		}
	}
	// A subscription that ends, e.g. because ctx is cancelled, before it
	// has synced is treated as having synced by Merge.
	if err := ctx.Err(); err != nil {
		return Snapshot{}, err
	}
	if !t.Synced() {
		return Snapshot{}, errSubscriptionEnded
	}
	return t.Snapshot(time.Now()), nil
}

var errSubscriptionEnded = errors.New("agentsessions: subscription ended before it was synced")
