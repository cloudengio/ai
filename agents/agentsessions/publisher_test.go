// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package agentsessions_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"cloudeng.io/ai/agents/agentsessions"
)

// fakeCollector is an in-memory collector whose sessions are set by tests.
type fakeCollector struct {
	name string
	*agentsessions.Publisher
	capacity int
}

func newFake(name string, opts ...agentsessions.PublisherOption) *fakeCollector {
	return &fakeCollector{name: name, Publisher: agentsessions.NewPublisher(opts...)}
}

func (f *fakeCollector) Name() string                      { return f.name }
func (f *fakeCollector) Surfaces() []agentsessions.Surface { return []agentsessions.Surface{"cli"} }
func (f *fakeCollector) Subscribe(ctx context.Context, filter agentsessions.Filter) (agentsessions.Subscription, error) {
	return f.Publisher.Subscribe(ctx, filter, f.capacity)
}

var t0 = time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)

func running(agent, id, prompt string) testSession {
	return testSession{agent: agent, id: id, surface: "cli", state: agentsessions.StateBusy, prompt: prompt, at: t0, started: t0}
}

func ended(s testSession) testSession {
	s.state = agentsessions.StateEnded
	s.ended = t0.Add(time.Minute)
	return s
}

func sessions(ss ...testSession) []agentsessions.Session {
	out := make([]agentsessions.Session, len(ss))
	for i, s := range ss {
		out[i] = s
	}
	return out
}

func next(t *testing.T, sub agentsessions.Subscription) agentsessions.Event {
	t.Helper()
	select {
	case ev, ok := <-sub.C():
		if !ok {
			t.Fatal("subscription ended unexpectedly")
		}
		return ev
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for an event")
	}
	return agentsessions.Event{}
}

func describe(ev agentsessions.Event) string {
	switch ev.Kind {
	case agentsessions.Synced:
		return "synced"
	case agentsessions.Errors:
		return fmt.Sprintf("errors:%d", len(ev.Errors))
	}
	prompt, _, _ := ev.Session.Prompt()
	return fmt.Sprintf("%v:%v:%v", ev.Kind, sessionID(ev.Session), prompt)
}

func expect(t *testing.T, sub agentsessions.Subscription, want ...string) {
	t.Helper()
	for _, w := range want {
		if got := describe(next(t, sub)); got != w {
			t.Fatalf("got event %q, want %q", got, w)
		}
	}
}

func expectEnd(t *testing.T, sub agentsessions.Subscription) {
	t.Helper()
	select {
	case ev, ok := <-sub.C():
		if ok {
			t.Fatalf("unexpected event: %v", describe(ev))
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for the subscription to end")
	}
}

func TestPublisherEvents(t *testing.T) {
	ctx := t.Context()
	p := agentsessions.NewPublisher()
	defer p.Close()
	a, b := running("x", "a", "pa"), running("x", "b", "pb")
	p.Sync(sessions(a, ended(b)), nil)

	live, err := p.Subscribe(ctx, agentsessions.Filter{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	all, err := p.Subscribe(ctx, agentsessions.Filter{IncludeEnded: true}, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer all.Close()

	expect(t, live, "existing:a:pa", "synced")
	expect(t, all, "existing:a:pa", "existing:b:pb", "synced")

	// No change, no events.
	p.Sync(sessions(a, ended(b)), nil)
	a2 := running("x", "a", "pa2")
	c := running("x", "c", "pc")
	p.Sync(sessions(a2, ended(b), c), nil)
	expect(t, live, "changed:a:pa2", "added:c:pc")
	expect(t, all, "changed:a:pa2", "added:c:pc")

	// a ends: it no longer matches the live filter.
	p.Upsert(ended(a2))
	expect(t, live, "removed:a:pa2")
	expect(t, all, "ended:a:pa2")

	// b is removed: it was never visible to the live subscription.
	p.Remove(agentsessions.Key{Agent: "x", ID: "b"})
	expect(t, all, "removed:b:pb")

	// An ended session that restarts is added to the live subscription.
	p.Upsert(a2)
	expect(t, live, "added:a:pa2")
	expect(t, all, "changed:a:pa2")

	errs := []agentsessions.SourceError{{Source: "s", Err: "e"}}
	p.ReportErrors(errs)
	expect(t, live, "errors:1")
	p.ReportErrors(errs) // unchanged
	p.Sync(sessions(a2), nil)
	expect(t, live, "removed:c:pc", "errors:0")
	expect(t, all, "errors:1", "removed:c:pc", "errors:0")

	got, gotErrs := p.Sessions()
	if len(got) != 1 || sessionID(got[0]) != "a" || len(gotErrs) != 0 {
		t.Errorf("Sessions: %v %v", got, gotErrs)
	}
}

func TestPublisherReplayErrors(t *testing.T) {
	p := agentsessions.NewPublisher()
	p.Sync(sessions(running("x", "a", "pa")), []agentsessions.SourceError{{Source: "s", Err: "e"}})
	sub, err := p.Subscribe(t.Context(), agentsessions.Filter{Agents: []string{"y"}}, 0)
	if err != nil {
		t.Fatal(err)
	}
	expect(t, sub, "errors:1", "synced")
	p.Close()
	expectEnd(t, sub)
	sub.Close() // after the publisher is closed, harmless.
	if _, err := p.Subscribe(t.Context(), agentsessions.Filter{}, 0); !errors.Is(err, agentsessions.ErrClosed) {
		t.Errorf("Subscribe after Close: %v", err)
	}
}

func TestSubscriptionEnds(t *testing.T) {
	p := agentsessions.NewPublisher()
	defer p.Close()
	sub, err := p.Subscribe(t.Context(), agentsessions.Filter{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	expect(t, sub, "synced")
	sub.Close()
	expectEnd(t, sub)
	sub.Close()

	ctx, cancel := context.WithCancel(t.Context())
	sub, err = p.Subscribe(ctx, agentsessions.Filter{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	// The subscription ends, possibly without sending synced.
	for range sub.C() {
	}
}

func TestPublisherActivation(t *testing.T) {
	var activations, deactivations atomic.Int32
	var p *agentsessions.Publisher
	fail := false
	p = agentsessions.NewPublisher(agentsessions.WithActivation(
		func(context.Context) error {
			if fail {
				return errors.New("oops")
			}
			n := activations.Add(1)
			p.Sync(sessions(running("x", "a", fmt.Sprintf("p%d", n))), nil)
			return nil
		},
		func() { deactivations.Add(1) }))
	defer p.Close()

	s1, err := p.Subscribe(t.Context(), agentsessions.Filter{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	expect(t, s1, "existing:a:p1", "synced")
	s2, err := p.Subscribe(t.Context(), agentsessions.Filter{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	expect(t, s2, "existing:a:p1", "synced")
	s1.Close()
	if got := deactivations.Load(); got != 0 {
		t.Errorf("deactivated with a subscription remaining: %v", got)
	}
	s2.Close()
	if a, d := activations.Load(), deactivations.Load(); a != 1 || d != 1 {
		t.Errorf("activations %v, deactivations %v", a, d)
	}
	s3, err := p.Subscribe(t.Context(), agentsessions.Filter{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	expect(t, s3, "existing:a:p2", "synced")
	s3.Close()

	fail = true
	if _, err := p.Subscribe(t.Context(), agentsessions.Filter{}, 0); err == nil || err.Error() != "oops" {
		t.Errorf("expected activation error: %v", err)
	}
	if a, d := activations.Load(), deactivations.Load(); a != 2 || d != 2 {
		t.Errorf("activations %v, deactivations %v", a, d)
	}
}

func TestSubscriptionResync(t *testing.T) {
	p := agentsessions.NewPublisher()
	defer p.Close()
	p.Sync(sessions(running("x", "gone", "g")), nil)
	sub, err := p.Subscribe(t.Context(), agentsessions.Filter{}, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	tr := agentsessions.NewTracker()
	tr.Apply(next(t, sub))
	tr.Apply(next(t, sub))
	if !tr.Synced() || tr.Len() != 1 {
		t.Fatalf("initial: synced %v, len %v", tr.Synced(), tr.Len())
	}
	// Publish more changes than the subscription buffers, without reading.
	for i := range 50 {
		p.Upsert(running("x", fmt.Sprintf("s%02d", i%10), fmt.Sprintf("p%d", i)))
	}
	p.Remove(agentsessions.Key{Agent: "x", ID: "gone"})
	want, _ := p.Sessions()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case ev := <-sub.C():
			tr.Apply(ev)
		case <-deadline:
			t.Fatalf("tracker never matched the publisher: %v", tr.Len())
		}
		got := tr.Snapshot(t0).Sessions
		if slices.EqualFunc(got, want, agentsessions.Equal) {
			break
		}
	}
	if sub.Dropped() == 0 {
		t.Errorf("expected drops")
	}
}

func TestMerge(t *testing.T) {
	ctx := t.Context()
	x, y := newFake("x"), newFake("y")
	defer x.Close()
	defer y.Close()
	x.Sync(sessions(running("x", "a", "pa")), []agentsessions.SourceError{{Source: "x", Err: "e"}})
	y.Sync(sessions(running("y", "b", "pb"), ended(running("y", "c", "pc"))), []agentsessions.SourceError{{Source: "y", Err: "e"}})

	snap, err := agentsessions.Collect(ctx, agentsessions.Filter{}, x, y)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(snap.Sessions); got != 2 {
		t.Errorf("sessions: %v", snap.Sessions)
	}
	if got := len(snap.Errors); got != 2 {
		t.Errorf("errors: %v", snap.Errors)
	}

	sub, err := agentsessions.Merge(ctx, agentsessions.Filter{IncludeEnded: true}, x, y)
	if err != nil {
		t.Fatal(err)
	}
	tr := agentsessions.NewTracker()
	synced := 0
	for !tr.Synced() {
		ev := next(t, sub)
		if ev.Kind == agentsessions.Synced {
			synced++
		}
		tr.Apply(ev)
	}
	if tr.Len() != 3 || synced != 1 {
		t.Errorf("len %v, synced %v", tr.Len(), synced)
	}
	y.ReportErrors(nil)
	ev := next(t, sub)
	if ev.Kind != agentsessions.Errors || len(ev.Errors) != 1 || ev.Errors[0].Source != "x" {
		t.Errorf("merged errors: %v", ev)
	}
	x.Upsert(running("x", "d", "pd"))
	expect(t, sub, "added:d:pd")
	if sub.Dropped() != 0 {
		t.Errorf("dropped: %v", sub.Dropped())
	}
	// The merged subscription ends when all of its collectors close.
	x.Close()
	y.Close()
	expectEnd(t, sub)
	sub.Close()
}

func TestCollectErrors(t *testing.T) {
	ctx := t.Context()
	x := newFake("x")
	x.Close()

	if _, err := agentsessions.Collect(ctx, agentsessions.Filter{}, newFake("z"), x); !errors.Is(err, agentsessions.ErrClosed) {
		t.Errorf("Collect with a closed collector: %v", err)
	}
	snap, err := agentsessions.Collect(ctx, agentsessions.Filter{})
	if err != nil || len(snap.Sessions) != 0 {
		t.Errorf("Collect of nothing: %v, %v", snap, err)
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := agentsessions.Collect(cctx, agentsessions.Filter{}, newFake("z")); !errors.Is(err, context.Canceled) {
		t.Errorf("Collect with a cancelled context: %v", err)
	}
}

type contentsSession struct {
	testSession
	cid string
}

func (s contentsSession) ContentsID() string { return s.cid }

func TestContentsIDChange(t *testing.T) {
	a := running("x", "a", "pa")
	noTranscript := contentsSession{testSession: a}
	withTranscript := contentsSession{testSession: a, cid: "/t/a.jsonl"}
	if !agentsessions.Equal(a, noTranscript) {
		t.Errorf("an empty ContentsID should equal no ContentsIdentifier")
	}
	if agentsessions.Equal(noTranscript, withTranscript) {
		t.Errorf("sessions with different ContentsIDs should not be equal")
	}

	p := agentsessions.NewPublisher()
	defer p.Close()
	p.Upsert(noTranscript)
	sub, err := p.Subscribe(t.Context(), agentsessions.Filter{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	expect(t, sub, "existing:a:pa", "synced")
	p.Upsert(withTranscript)
	ev := next(t, sub)
	if got := describe(ev); got != "changed:a:pa" {
		t.Fatalf("got %q, want changed:a:pa", got)
	}
	if got := agentsessions.ContentsID(ev.Session); got != "/t/a.jsonl" {
		t.Errorf("ContentsID: got %q", got)
	}
	ss, _ := p.Sessions()
	if got := agentsessions.ContentsID(ss[0]); got != "/t/a.jsonl" {
		t.Errorf("stored ContentsID: got %q", got)
	}
}
