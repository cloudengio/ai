// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package dashboard

import (
	"time"

	"cloudeng.io/ai/agents/agentsessions"
	"cloudeng.io/ai/agents/agentsessions/agy"
	"cloudeng.io/ai/agents/agentsessions/claude"
)

// Agent names.
const (
	AgentClaude = claude.AgentName
	AgentAgy    = agy.AgentName
)

// Surface names.
const (
	SurfaceCLI    = agentsessions.SurfaceCLI
	SurfaceVSCode = agentsessions.SurfaceVSCode
	SurfaceApp    = agentsessions.SurfaceApp
)

// Session states.
const (
	StateBusy   = agentsessions.StateBusy
	StateIdle   = agentsessions.StateIdle
	StateActive = agentsessions.StateActive
	StateEnded  = agentsessions.StateEnded
)

// Type aliases for agentsessions types used by the dashboard.
type (
	Surface     = agentsessions.Surface
	Session     = agentsessions.Session
	SessionInfo = agentsessions.SessionInfo
	SourceError = agentsessions.SourceError
	Filter      = agentsessions.Filter
	Snapshot    = agentsessions.Snapshot
	Scanner     = agentsessions.Scanner
	Watcher     = agentsessions.Watcher
	WatchOption = agentsessions.WatchOption
)

// NewWatcher creates an agentsessions.Watcher for scanner with opts.
func NewWatcher(scanner *Scanner, opts ...WatchOption) *Watcher {
	return agentsessions.NewWatcher(scanner, opts...)
}

// FilterAndSort filters sessions according to f and sorts them newest first.
func FilterAndSort(sessions []Session, f Filter, now time.Time) []Session {
	return agentsessions.FilterAndSort(sessions, f, now)
}
