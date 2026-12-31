// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package dashboard

import (
	"context"
	"errors"
	"time"

	"cloudeng.io/ai/agents/agentsessions"
)

// Sessions is the set of collectors whose sessions are displayed, and the
// filter applied to them.
type Sessions struct {
	Filter     Filter
	Collectors []agentsessions.Collector
}

// Collect returns a Snapshot of the sessions that match s.Filter.
func (s Sessions) Collect(ctx context.Context) (Snapshot, error) {
	return agentsessions.Collect(ctx, s.Filter, s.Collectors...)
}

// Watch calls fn with a Snapshot of the sessions that match s.Filter once
// the collectors have sent their existing sessions, and again whenever they
// change, until ctx is cancelled, the collectors are closed, or fn returns
// an error, which Watch returns. Changes that arrive together are reported
// in a single Snapshot.
func (s Sessions) Watch(ctx context.Context, fn func(Snapshot) error) error {
	sub, err := agentsessions.Merge(ctx, s.Filter, s.Collectors...)
	if err != nil {
		return err
	}
	defer sub.Close()
	t := agentsessions.NewTracker()
	for ev := range sub.C() {
		t.Apply(ev)
		if !drain(sub, t) {
			return nil
		}
		if !t.Synced() {
			continue
		}
		if err := fn(t.Snapshot(time.Now())); err != nil {
			return err
		}
	}
	return nil
}

// drain applies the events that are immediately available from sub to t,
// returning false if sub has ended.
func drain(sub agentsessions.Subscription, t *agentsessions.Tracker) bool {
	for {
		select {
		case ev, ok := <-sub.C():
			if !ok {
				return false
			}
			t.Apply(ev)
		default:
			return true
		}
	}
}

// Close closes all of the collectors.
func (s Sessions) Close() error {
	var errs []error
	for _, c := range s.Collectors {
		errs = append(errs, c.Close())
	}
	return errors.Join(errs...)
}
