// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package dashboard

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"cloudeng.io/ai/agents/agentsessions"
	"cloudeng.io/logging/pagedlog"
)

// maxEntriesLimit is the largest page of entries served.
const maxEntriesLimit = 1000

// session returns the session with key k in the latest snapshot.
func (s *WebServer) session(k agentsessions.Key) (Session, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, sess := range s.latest.Sessions {
		if agentsessions.KeyOf(sess) == k {
			return sess, true
		}
	}
	return nil, false
}

// parseQuery parses the query parameters of an entries request:
//
//	dir=backward|forward  the direction to read (default backward, newest first)
//	from=<position>       where to continue reading, as returned in "next"
//	limit=<n>             the maximum number of entries (default 100, at most 1000)
//	kinds=<k1,k2,...>     the kinds of entries, e.g. prompt,response
//	since, until=<RFC3339 time>
//	contains=<text>       entries containing text, ignoring case
func parseQuery(v url.Values) (agentsessions.Query, error) {
	var q agentsessions.Query
	switch v.Get("dir") {
	case "", "backward":
	case "forward":
		q.Direction = agentsessions.Forward
	default:
		return q, fmt.Errorf("invalid dir %q: must be backward or forward", v.Get("dir"))
	}
	q.From = agentsessions.Position(v.Get("from"))
	if l := v.Get("limit"); l != "" {
		n, err := strconv.Atoi(l)
		if err != nil || n <= 0 {
			return q, fmt.Errorf("invalid limit %q", l)
		}
		q.Limit = min(n, maxEntriesLimit)
	}
	if k := v.Get("kinds"); k != "" {
		for name := range strings.SplitSeq(k, ",") {
			trimmed := strings.TrimSpace(name)
			var kind agentsessions.EntryKind
			_ = kind.UnmarshalText([]byte(trimmed))
			if trimmed != kind.String() {
				return q, fmt.Errorf("invalid kind %q", trimmed)
			}
			q.Filter.Kinds = append(q.Filter.Kinds, kind)
		}
	}
	for _, p := range []struct {
		name string
		t    *time.Time
	}{{"since", &q.Filter.Since}, {"until", &q.Filter.Until}} {
		if tv := v.Get(p.name); tv != "" {
			t, err := time.Parse(time.RFC3339, tv)
			if err != nil {
				return q, fmt.Errorf("invalid %v %q: %w", p.name, tv, err)
			}
			*p.t = t
		}
	}
	q.Filter.Contains = v.Get("contains")
	return q, nil
}

// handleEntries serves a page of a session's contents, see parseQuery.
func (s *WebServer) handleEntries(w http.ResponseWriter, r *http.Request) {
	key := agentsessions.Key{Agent: r.PathValue("agent"), ID: r.PathValue("id")}
	sess, ok := s.session(key)
	if !ok {
		http.Error(w, "session not found", http.StatusNotFound)
		return
	}
	q, err := parseQuery(r.URL.Query())
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	page, err := sess.Contents().Page(r.Context(), q)
	switch {
	case errors.Is(err, agentsessions.ErrNoContents):
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	case errors.Is(err, pagedlog.ErrInvalidCursor):
		http.Error(w, "invalid from position", http.StatusBadRequest)
		return
	case err != nil:
		http.Error(w, "failed to read session contents", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(page)
}
