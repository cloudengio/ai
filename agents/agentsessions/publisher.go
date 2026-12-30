// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package agentsessions

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"
	"sync"
	"time"

	"cloudeng.io/sync/patterns"
)

// ErrClosed is returned when subscribing to a closed Publisher or Collector.
var ErrClosed = errors.New("agentsessions: closed")

// change is a change to the sessions held by a Publisher, as published to
// its subscriptions.
type change struct {
	seq     uint64
	kind    EventKind // Added, Changed, Ended, Removed or Errors
	session Session
	errs    []SourceError
}

// Publisher maintains the current set of a collector's sessions, and of the
// errors it has encountered, and implements subscriptions to them: a
// collector that can describe the sessions it knows of, whenever it learns
// of a change to them, can implement Collector.Subscribe using a Publisher.
// It makes no assumption as to how the collector discovers its sessions.
//
// A Publisher compares the sessions it is given with those it holds to
// determine which have been added, changed, ended or removed. Each
// subscription applies its own filter to these changes, so that the events
// it sends describe the sessions that match its filter, see EventKind.
type Publisher struct {
	ps   *patterns.PubSub[change]
	done chan struct{} // closed by Close
	wg   sync.WaitGroup

	actMu      sync.Mutex // serializes activate and deactivate
	active     int        // number of subscriptions, guarded by actMu
	activate   func(context.Context) error
	deactivate func()

	mu       sync.Mutex
	closed   bool
	seq      uint64
	sessions map[Key]Session
	errs     []SourceError
}

// PublisherOption configures a Publisher.
type PublisherOption func(*Publisher)

// WithActivation configures a Publisher to call activate when it gains its
// first subscription, and deactivate when it loses its last, so that a
// collector need only discover sessions while there are subscribers.
// activate is called before the new subscription is sent the existing
// sessions, so that it can determine them, by calling Sync, first; if it
// returns an error, so does Subscribe. The ctx passed to activate is that
// passed to Subscribe, and is cancelled when that subscription ends, so
// activate should not use it to govern work that continues until
// deactivate is called.
func WithActivation(activate func(ctx context.Context) error, deactivate func()) PublisherOption {
	return func(p *Publisher) {
		p.activate = activate
		p.deactivate = deactivate
	}
}

// NewPublisher returns a new Publisher.
func NewPublisher(opts ...PublisherOption) *Publisher {
	p := &Publisher{
		ps:       patterns.NewPubSub[change](),
		done:     make(chan struct{}),
		sessions: map[Key]Session{},
	}
	for _, opt := range opts {
		opt(p)
	}
	return p
}

// Sync replaces the sessions and errors held by p with sessions and errs,
// publishing an event for every session that has been added, changed, ended
// or removed, and an Errors event if errs differs from the errors
// previously held.
func (p *Publisher) Sync(sessions []Session, errs []SourceError) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return
	}
	seen := make(map[Key]bool, len(sessions))
	for _, s := range sessions {
		k := KeyOf(s)
		seen[k] = true
		p.upsertLocked(k, s)
	}
	removed := slices.SortedFunc(maps.Keys(p.sessions), compareKeys)
	for _, k := range removed {
		if !seen[k] {
			p.removeLocked(k)
		}
	}
	p.setErrorsLocked(errs)
}

// Upsert adds or updates a single session.
func (p *Publisher) Upsert(s Session) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.closed {
		p.upsertLocked(KeyOf(s), s)
	}
}

// Remove removes a single session.
func (p *Publisher) Remove(k Key) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.closed {
		p.removeLocked(k)
	}
}

// ReportErrors replaces the errors held by p.
func (p *Publisher) ReportErrors(errs []SourceError) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.closed {
		p.setErrorsLocked(errs)
	}
}

// Sessions returns the sessions, sorted by SortSessions, and errors
// currently held by p.
func (p *Publisher) Sessions() ([]Session, []SourceError) {
	p.mu.Lock()
	defer p.mu.Unlock()
	sessions := slices.Collect(maps.Values(p.sessions))
	SortSessions(sessions)
	return sessions, slices.Clone(p.errs)
}

func compareKeys(a, b Key) int {
	if c := cmp.Compare(a.Agent, b.Agent); c != 0 {
		return c
	}
	return cmp.Compare(a.ID, b.ID)
}

func (p *Publisher) publishLocked(c change) {
	p.seq++
	c.seq = p.seq
	p.ps.Publish(c)
}

func (p *Publisher) upsertLocked(k Key, s Session) {
	kind := Added
	if old, ok := p.sessions[k]; ok {
		if Equal(old, s) {
			return
		}
		_, wasRunning, _, _ := old.State()
		_, running, _, _ := s.State()
		kind = Changed
		if wasRunning && !running {
			kind = Ended
		}
	}
	p.sessions[k] = s
	p.publishLocked(change{kind: kind, session: s})
}

func (p *Publisher) removeLocked(k Key) {
	old, ok := p.sessions[k]
	if !ok {
		return
	}
	delete(p.sessions, k)
	p.publishLocked(change{kind: Removed, session: old})
}

func (p *Publisher) setErrorsLocked(errs []SourceError) {
	if slices.Equal(errs, p.errs) {
		return
	}
	p.errs = slices.Clone(errs)
	p.publishLocked(change{kind: Errors, errs: p.errs})
}

func (p *Publisher) snapshotLocked() (map[Key]Session, uint64, []SourceError) {
	return maps.Clone(p.sessions), p.seq, p.errs
}

func (p *Publisher) snapshot() (map[Key]Session, uint64, []SourceError) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.snapshotLocked()
}

func (p *Publisher) acquire(ctx context.Context) error {
	p.actMu.Lock()
	defer p.actMu.Unlock()
	if p.active == 0 && p.activate != nil {
		if err := p.activate(ctx); err != nil {
			return err
		}
	}
	p.active++
	return nil
}

func (p *Publisher) release() {
	p.actMu.Lock()
	defer p.actMu.Unlock()
	p.active--
	if p.active == 0 && p.deactivate != nil {
		p.deactivate()
	}
}

// Subscribe returns a Subscription to the sessions held by p that match f,
// as described for Collector.Subscribe. capacity is the number of changes
// buffered for the subscription, see patterns.PubSub; a subscription that
// falls further behind is resynchronized, see Subscription.Dropped.
func (p *Publisher) Subscribe(ctx context.Context, f Filter, capacity int) (Subscription, error) {
	if err := p.acquire(ctx); err != nil {
		return nil, err
	}
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		p.release()
		return nil, ErrClosed
	}
	ctx, cancel := context.WithCancel(ctx)
	s := &subscription{
		p:       p,
		filter:  f,
		ctx:     ctx,
		cancel:  cancel,
		in:      p.ps.Subscribe(ctx, capacity),
		out:     make(chan Event),
		exited:  make(chan struct{}),
		visible: map[Key]Session{},
	}
	snap, seq, errs := p.snapshotLocked()
	p.wg.Add(1)
	p.mu.Unlock()
	go s.run(snap, seq, errs)
	return s, nil
}

// Close ends all subscriptions, waiting for them to finish, and discards
// any further changes. It is safe to call more than once.
func (p *Publisher) Close() error {
	p.mu.Lock()
	if !p.closed {
		p.closed = true
		close(p.done)
		p.ps.Close()
	}
	p.mu.Unlock()
	p.wg.Wait()
	return nil
}

type subscription struct {
	p       *Publisher
	filter  Filter
	ctx     context.Context
	cancel  context.CancelFunc
	in      *patterns.Subscriber[change]
	out     chan Event
	exited  chan struct{}
	seq     uint64          // the last change applied
	visible map[Key]Session // sessions sent to the subscriber
	errs    []SourceError   // errors sent to the subscriber
	dropped uint64          // in.Dropped() when last resynchronized
}

func (s *subscription) C() <-chan Event { return s.out }

func (s *subscription) Dropped() uint64 { return s.in.Dropped() }

func (s *subscription) Close() {
	s.cancel()
	<-s.exited
}

func (s *subscription) run(snap map[Key]Session, seq uint64, errs []SourceError) {
	defer func() {
		s.cancel()
		s.p.ps.Unsubscribe(s.in)
		// Release before signalling that the subscription has ended, so
		// that the publisher is deactivated, if this was its last
		// subscription, by the time Close returns.
		s.p.release()
		close(s.out)
		close(s.exited)
		s.p.wg.Done()
	}()
	if !s.resync(snap, seq, errs, true) {
		return
	}
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-s.p.done:
			return
		case c, ok := <-s.in.C():
			if !ok {
				return
			}
			if d := s.in.Dropped(); d != s.dropped {
				// Changes have been lost: resynchronize with the
				// publisher's current state, which includes c and any
				// changes still buffered, and so skip them.
				s.dropped = d
				snap, seq, errs := s.p.snapshot()
				if !s.resync(snap, seq, errs, false) {
					return
				}
			}
			if c.seq <= s.seq {
				continue
			}
			s.seq = c.seq
			if !s.apply(c) {
				return
			}
		}
	}
}

func (s *subscription) send(ev Event) bool {
	select {
	case s.out <- ev:
		return true
	case <-s.ctx.Done():
	case <-s.p.done:
	}
	return false
}

// resync sends the subscriber Existing events for the sessions in snap that
// match its filter and that it has not been sent, or has been sent in an
// earlier state, and Removed events for those it has been sent that are no
// longer in snap or no longer match, followed by Synced.
func (s *subscription) resync(snap map[Key]Session, seq uint64, errs []SourceError, first bool) bool {
	now := time.Now()
	matched := make([]Session, 0, len(snap))
	for _, sess := range snap {
		if MatchesFilter(sess, s.filter, now) {
			matched = append(matched, sess)
		}
	}
	SortSessions(matched)
	keep := make(map[Key]bool, len(matched))
	for _, sess := range matched {
		k := KeyOf(sess)
		keep[k] = true
		if prev, ok := s.visible[k]; ok && Equal(prev, sess) {
			continue
		}
		s.visible[k] = sess
		if !s.send(Event{Kind: Existing, Session: sess}) {
			return false
		}
	}
	for _, k := range slices.SortedFunc(maps.Keys(s.visible), compareKeys) {
		if keep[k] {
			continue
		}
		sess := s.visible[k]
		delete(s.visible, k)
		if !s.send(Event{Kind: Removed, Session: sess}) {
			return false
		}
	}
	if (first && len(errs) > 0) || (!first && !slices.Equal(errs, s.errs)) {
		s.errs = errs
		if !s.send(Event{Kind: Errors, Errors: slices.Clone(errs)}) {
			return false
		}
	}
	s.seq = seq
	return s.send(Event{Kind: Synced})
}

// apply sends the subscriber the event, if any, that describes c as a
// change to the sessions that match its filter.
func (s *subscription) apply(c change) bool {
	switch c.kind {
	case Errors:
		s.errs = c.errs
		return s.send(Event{Kind: Errors, Errors: slices.Clone(c.errs)})
	case Removed:
		k := KeyOf(c.session)
		if _, ok := s.visible[k]; !ok {
			return true
		}
		delete(s.visible, k)
		return s.send(Event{Kind: Removed, Session: c.session})
	}
	k := KeyOf(c.session)
	_, was := s.visible[k]
	matches := MatchesFilter(c.session, s.filter, time.Now())
	var kind EventKind
	switch {
	case matches && !was:
		kind = Added
	case matches:
		kind = c.kind
		if kind == Added {
			kind = Changed
		}
	case was:
		kind = Removed
	default:
		return true
	}
	if kind == Removed {
		delete(s.visible, k)
	} else {
		s.visible[k] = c.session
	}
	return s.send(Event{Kind: kind, Session: c.session})
}
