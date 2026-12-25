// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package dashboard

import (
	"cmp"
	"slices"
	"time"

	"cloudeng.io/cmdutil/flags"
)

// Agent names.
const (
	AgentClaude = "claude"
	AgentAgy    = "agy"
)

// Surface names.
const (
	SurfaceCLI    = "cli"
	SurfaceVSCode = "vscode"
	SurfaceApp    = "app"
)

// Session states.
const (
	StateBusy   = "busy"
	StateIdle   = "idle"
	StateActive = "active"
	StateEnded  = "ended"
)

// Session describes a single Claude Code or Antigravity session.
type Session struct {
	Agent          string    `json:"agent"`
	Surface        string    `json:"surface"`
	SessionID      string    `json:"sessionId"`
	PID            int       `json:"pid,omitempty"`
	State          string    `json:"state"`
	WorkingDir     string    `json:"workingDir"`
	LastPrompt     string    `json:"lastPrompt"`
	LastPromptTime time.Time `json:"lastPromptTime"`
	StartedAt      time.Time `json:"startedAt,omitempty"`
	EndedAt        time.Time `json:"endedAt,omitempty"`
	Version        string    `json:"version,omitempty"`
}

// IsRunning reports whether the session's process is currently active.
func (s Session) IsRunning() bool {
	return s.State == StateBusy || s.State == StateIdle || s.State == StateActive
}

// SourceError records a non-fatal error encountered while scanning a source.
type SourceError struct {
	Source string `json:"source"`
	Err    string `json:"error"`
}

// Filter controls which sessions are included in output.
type Filter struct {
	Agents       []string
	Surface      string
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

// FilterAndSort filters sessions according to f and sorts them newest first.
// Active sessions are always retained regardless of Since.
func FilterAndSort(sessions []Session, f Filter, now time.Time) []Session {
	var out []Session
	for _, s := range sessions {
		if matchesFilter(s, f, now) {
			out = append(out, s)
		}
	}
	slices.SortFunc(out, func(a, b Session) int {
		if c := b.LastPromptTime.Compare(a.LastPromptTime); c != 0 {
			return c
		}
		if c := cmp.Compare(a.Agent, b.Agent); c != 0 {
			return c
		}
		return cmp.Compare(a.SessionID, b.SessionID)
	})
	return out
}

func matchesFilter(s Session, f Filter, now time.Time) bool {
	if len(f.Agents) > 0 && !slices.Contains(f.Agents, s.Agent) {
		return false
	}
	if f.Surface != "" && f.Surface != "all" && s.Surface != f.Surface {
		return false
	}
	includeEnded := f.IncludeEnded || !f.Ended.IsDefault()
	if !includeEnded && !s.IsRunning() {
		return false
	}
	return matchesTimeFilters(s, f, now)
}

func matchesTimeFilters(s Session, f Filter, now time.Time) bool {
	if f.Since > 0 && !s.IsRunning() {
		if s.LastPromptTime.IsZero() || now.Sub(s.LastPromptTime) > f.Since {
			return false
		}
	}
	if !f.Started.IsDefault() && (s.StartedAt.IsZero() || !f.Started.Contains(s.StartedAt)) {
		return false
	}
	if !f.Ended.IsDefault() && (s.IsRunning() || s.EndedAt.IsZero() || !f.Ended.Contains(s.EndedAt)) {
		return false
	}
	return true
}
