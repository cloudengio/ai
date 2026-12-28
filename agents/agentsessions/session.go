// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

// Package agentsessions defines a generic Collector and Session interface and
// shared types for discovering, describing, filtering, and watching AI coding
// agent sessions.
package agentsessions

import (
	"cmp"
	"encoding/json"
	"slices"
	"time"

	"cloudeng.io/cmdutil/flags"
)

// Surface identifies the UI or execution environment of a session.
type Surface string

// Common surface names.
const (
	SurfaceCLI    Surface = "cli"
	SurfaceVSCode Surface = "vscode"
	SurfaceApp    Surface = "app"
)

// Session states.
const (
	StateBusy   = "busy"
	StateIdle   = "idle"
	StateActive = "active"
	StateEnded  = "ended"
)

// Session describes a single AI coding agent session.
type Session interface {
	Agent() string
	Surface() Surface
	SessionID() string
	PID() int
	State() string
	IsRunning() bool
	WorkingDir() string
	LastPrompt() string
	LastPromptTime() time.Time
	StartedAt() time.Time
	EndedAt() time.Time
	Version() string
}

// SessionInfo is a concrete, JSON-serializable implementation of Session that
// agent-specific session types can embed or return.
type SessionInfo struct {
	AgentName    string    `json:"agent"`
	SurfaceType  Surface   `json:"surface"`
	ID           string    `json:"sessionId"`
	ProcessID    int       `json:"pid,omitempty"`
	SessionState string    `json:"state"`
	Dir          string    `json:"workingDir"`
	Prompt       string    `json:"lastPrompt"`
	PromptTime   time.Time `json:"lastPromptTime"`
	Start        time.Time `json:"startedAt,omitempty"`
	End          time.Time `json:"endedAt,omitempty"`
	AgentVersion string    `json:"version,omitempty"`
}

func (s SessionInfo) Agent() string             { return s.AgentName }
func (s SessionInfo) Surface() Surface          { return s.SurfaceType }
func (s SessionInfo) SessionID() string         { return s.ID }
func (s SessionInfo) PID() int                  { return s.ProcessID }
func (s SessionInfo) State() string             { return s.SessionState }
func (s SessionInfo) WorkingDir() string        { return s.Dir }
func (s SessionInfo) LastPrompt() string        { return s.Prompt }
func (s SessionInfo) LastPromptTime() time.Time { return s.PromptTime }
func (s SessionInfo) StartedAt() time.Time      { return s.Start }
func (s SessionInfo) EndedAt() time.Time        { return s.End }
func (s SessionInfo) Version() string           { return s.AgentVersion }

// IsRunning reports whether the session's process is currently active.
func (s SessionInfo) IsRunning() bool {
	return s.SessionState == StateBusy || s.SessionState == StateIdle || s.SessionState == StateActive
}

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

// UnmarshalJSON decodes a Snapshot, populating Sessions with SessionInfo values.
func (s *Snapshot) UnmarshalJSON(data []byte) error {
	var raw struct {
		GeneratedAt time.Time     `json:"generatedAt"`
		Sessions    []SessionInfo `json:"sessions"`
		Errors      []SourceError `json:"errors,omitempty"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	s.GeneratedAt = raw.GeneratedAt
	s.Errors = raw.Errors
	s.Sessions = make([]Session, len(raw.Sessions))
	for i, info := range raw.Sessions {
		s.Sessions[i] = info
	}
	return nil
}

// MatchesFilter reports whether s satisfies f at time now.
// Active sessions are always retained regardless of Since.
func MatchesFilter(s Session, f Filter, now time.Time) bool {
	if len(f.Agents) > 0 && !slices.Contains(f.Agents, s.Agent()) {
		return false
	}
	if len(f.Surfaces) > 0 && !slices.Contains(f.Surfaces, s.Surface()) {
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
		if s.LastPromptTime().IsZero() || now.Sub(s.LastPromptTime()) > f.Since {
			return false
		}
	}
	if !f.Started.IsDefault() && (s.StartedAt().IsZero() || !f.Started.Contains(s.StartedAt())) {
		return false
	}
	if !f.Ended.IsDefault() && (s.IsRunning() || s.EndedAt().IsZero() || !f.Ended.Contains(s.EndedAt())) {
		return false
	}
	return true
}

// SortSessions sorts sessions newest first, breaking ties by agent and session ID.
func SortSessions(sessions []Session) {
	slices.SortFunc(sessions, func(a, b Session) int {
		if c := b.LastPromptTime().Compare(a.LastPromptTime()); c != 0 {
			return c
		}
		if c := cmp.Compare(a.Agent(), b.Agent()); c != 0 {
			return c
		}
		return cmp.Compare(a.SessionID(), b.SessionID())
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
