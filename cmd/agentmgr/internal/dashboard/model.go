// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package dashboard

import (
	"cloudeng.io/ai/agents/agentsessions"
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
	SourceError = agentsessions.SourceError
	Filter      = agentsessions.Filter
	Snapshot    = agentsessions.Snapshot
)
