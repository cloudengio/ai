// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package agentsessions

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	"cloudeng.io/cmdutil/flags"
	"cloudeng.io/cmdutil/registry"
)

// SourceError records a non-fatal error encountered while scanning a source.
type SourceError struct {
	Source string `json:"source"`
	Err    string `json:"error"`
}

// Filter controls which sessions are included in output.
type Filter struct {
	Agents       []string
	Surfaces     []Surface
	IncludeEnded bool
	Since        time.Duration
	Started      flags.TimeInterval
	Ended        flags.TimeInterval
}

// Snapshot holds the collected sessions and any per-source errors from a scan.
type Snapshot struct {
	GeneratedAt time.Time     `json:"generatedAt"`
	Sessions    []Session     `json:"sessions"`
	Errors      []SourceError `json:"errors,omitempty"`
}

// MatchesFilter reports whether s satisfies f at time now.
// Active sessions are always retained regardless of Since.
func MatchesFilter(s Session, f Filter, now time.Time) bool {
	agent, _, _, surface, _ := s.Agent()
	if len(f.Agents) > 0 && !slices.Contains(f.Agents, agent) {
		return false
	}
	if len(f.Surfaces) > 0 && !slices.Contains(f.Surfaces, surface) {
		return false
	}
	_, running, started, ended := s.State()
	includeEnded := f.IncludeEnded || !f.Ended.IsDefault()
	if !includeEnded && !running {
		return false
	}
	_, _, promptTime := s.Prompt()
	return matchesTimeFilters(running, started, ended, promptTime, f, now)
}

func matchesTimeFilters(running bool, started, ended, promptTime time.Time, f Filter, now time.Time) bool {
	if f.Since > 0 && !running {
		if promptTime.IsZero() || now.Sub(promptTime) > f.Since {
			return false
		}
	}
	if !f.Started.IsDefault() && (started.IsZero() || !f.Started.Contains(started)) {
		return false
	}
	if !f.Ended.IsDefault() && (running || ended.IsZero() || !f.Ended.Contains(ended)) {
		return false
	}
	return true
}

// SortSessions sorts sessions newest first, breaking ties by agent and session ID.
func SortSessions(sessions []Session) {
	slices.SortFunc(sessions, func(a, b Session) int {
		_, _, ta := a.Prompt()
		_, _, tb := b.Prompt()
		if c := tb.Compare(ta); c != 0 {
			return c
		}
		agA, idA, _, _, _ := a.Agent()
		agB, idB, _, _, _ := b.Agent()
		if c := cmp.Compare(agA, agB); c != 0 {
			return c
		}
		return cmp.Compare(idA, idB)
	})
}

// FilterAndSort filters sessions according to f and sorts them newest first.
func FilterAndSort(sessions []Session, f Filter, now time.Time) []Session {
	var out []Session
	for _, s := range sessions {
		if MatchesFilter(s, f, now) {
			out = append(out, s)
		}
	}
	SortSessions(out)
	return out
}

// Collector discovers the sessions of a single AI coding agent and
// publishes them to its subscribers. Its methods may be called concurrently.
type Collector interface {
	// Name returns the CLI/config identifier for the agent.
	Name() string
	// Surfaces returns the surfaces that this collector can collect over.
	Surfaces() []Surface
	// Subscribe returns a Subscription to the sessions that match f, which
	// is sent an Existing event for every session that matches f when it is
	// created, then a Synced event, and then events for the sessions that
	// are added, change, end or are removed. The collector is responsible
	// for all filtering, including f.Agents and f.Surfaces. The
	// subscription ends when ctx is cancelled, it is closed, or the
	// collector is closed.
	Subscribe(ctx context.Context, f Filter) (Subscription, error)
	// Close releases the collector's resources and ends its subscriptions.
	Close() error
}

// EventKind identifies the kind of an Event.
type EventKind int

// Event kinds. The kinds describe changes as seen by a subscriber, i.e. to
// the sessions that match its filter: a session that changes so that it
// matches is Added, and one that changes so that it no longer matches,
// such as one that ends when ended sessions are not wanted, is Removed.
const (
	// Existing is sent for every matching session when a subscription is
	// created, or when it is resynchronized.
	Existing EventKind = iota
	// Synced is sent once all of the Existing events have been sent.
	Synced
	// Added is sent for a session that has been created, or that now matches.
	Added
	// Changed is sent for a session whose state or prompt has changed.
	Changed
	// Ended is sent for a session that has ended.
	Ended
	// Removed is sent for a session that no longer exists, or no longer
	// matches.
	Removed
	// Errors is sent with the errors encountered by the collector whenever
	// they change; Event.Errors replaces those sent previously.
	Errors
)

var eventKindNames = []string{"existing", "synced", "added", "changed", "ended", "removed", "errors"}

// String implements fmt.Stringer.
func (k EventKind) String() string {
	if k < 0 || int(k) >= len(eventKindNames) {
		return fmt.Sprintf("EventKind(%d)", int(k))
	}
	return eventKindNames[k]
}

// Event is sent to a Subscription.
type Event struct {
	Kind EventKind
	// Session is set for all kinds but Synced and Errors.
	Session Session
	// Errors is set for Errors events.
	Errors []SourceError
}

// Subscription is a subscription to a collector's sessions.
type Subscription interface {
	// C returns the channel that events are sent on, which is closed when
	// the subscription ends.
	C() <-chan Event
	// Dropped returns the number of events that could not be delivered
	// because the subscriber did not keep up. A Subscription resynchronizes
	// a subscriber that falls behind by sending it Existing events, for
	// sessions that have been added or changed, and Removed events, for
	// those that have gone, followed by Synced, so that a subscriber that
	// maintains a set of sessions need not do anything; Dropped is for
	// information only.
	Dropped() uint64
	// Close ends the subscription. It is safe to call more than once.
	Close()
}

var collectors registry.T[Collector]

// Register registers a factory for the Collector with the given name.
// Collector packages do not register themselves: applications call Register,
// once per agent, for the agents they support so that they only link those
// agents' implementations.
func Register(name string, factory registry.New[Collector]) {
	collectors.Register(name, factory)
}

// New creates the Collector registered under name, passing args to its
// factory. The error wraps registry.ErrUnknownKey if no collector is
// registered under name.
func New(ctx context.Context, name string, args ...any) (Collector, error) {
	factory := collectors.Get(name)
	if factory == nil {
		return nil, fmt.Errorf("collector %q: %w", name, registry.ErrUnknownKey)
	}
	return factory(ctx, args...)
}

// Names returns the sorted names of all registered Collectors.
func Names() []string { return collectors.Keys() }

// SupportsAny reports whether c supports at least one of the wanted surfaces.
// It returns true if wanted is empty.
func SupportsAny(c Collector, wanted []Surface) bool {
	if len(wanted) == 0 {
		return true
	}
	return slices.ContainsFunc(c.Surfaces(), func(s Surface) bool {
		return slices.Contains(wanted, s)
	})
}

// Excludes reports whether f excludes all of c's sessions because it selects
// other agents, or only surfaces that c does not support. A collector can
// use it to avoid discovering sessions for a subscription that would match
// none of them, returning NoSessions instead.
func Excludes(c Collector, f Filter) bool {
	if len(f.Agents) > 0 && !slices.Contains(f.Agents, c.Name()) {
		return true
	}
	return !SupportsAny(c, f.Surfaces)
}

// NoSessions returns a Subscription that sends only a Synced event and then
// remains open, sending nothing more, until it is closed or ctx is cancelled.
func NoSessions(ctx context.Context) Subscription {
	ctx, cancel := context.WithCancel(ctx)
	s := &noSessions{cancel: cancel, out: make(chan Event), exited: make(chan struct{})}
	go func() {
		defer close(s.exited)
		defer close(s.out)
		select {
		case s.out <- Event{Kind: Synced}:
		case <-ctx.Done():
			return
		}
		<-ctx.Done()
	}()
	return s
}

type noSessions struct {
	cancel context.CancelFunc
	out    chan Event
	exited chan struct{}
}

func (s *noSessions) C() <-chan Event { return s.out }
func (s *noSessions) Dropped() uint64 { return 0 }
func (s *noSessions) Close() {
	s.cancel()
	<-s.exited
}
