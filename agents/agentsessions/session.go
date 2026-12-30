// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

// Package agentsessions defines generic interfaces and shared types for
// discovering, describing, filtering and following AI coding agent sessions,
// and for reading their contents.
//
// A Collector discovers the sessions of one agent and publishes them to
// subscribers: a new Subscription is sent every existing session, then a
// Synced event, and then an event for every session that is added, changes,
// ends or is removed. How a collector discovers sessions is up to it; the
// package makes no assumption that they are recorded in local files. Publisher
// implements the subscription side for collectors that can describe the
// sessions they know of, and Merge and Collect combine the sessions of several
// collectors.
//
// The contents of a session, i.e. its prompts, responses and tool calls,
// are read a page at a time, newest or oldest first, via Contents.
package agentsessions

import (
	"encoding/json"
	"time"
)

// Surface identifies the UI or execution environment of a session.
type Surface string

// Session states.
const (
	StateBusy   = "busy"
	StateIdle   = "idle"
	StateActive = "active"
	StateEnded  = "ended"
)

// Session describes a single AI coding agent session. The values it returns
// must not change: a collector describes a change to a session by publishing
// a new Session.
type Session interface {
	json.Marshaler
	// Agent returns the agent name, session ID, agent version, surface, and PID.
	Agent() (name, id, version string, surface Surface, pid int)
	// State returns the session state, whether it is currently running, and
	// its start and end times.
	State() (state string, running bool, started, ended time.Time)
	// Prompt returns the last prompt text, its working directory, and its
	// timestamp.
	Prompt() (text, dir string, at time.Time)
	// Contents returns the means of reading the session's contents. It is
	// never nil, but may be NoContents.
	Contents() Contents
}

// Key identifies a session: session IDs are unique to an agent.
type Key struct {
	Agent string
	ID    string
}

// KeyOf returns the Key for s.
func KeyOf(s Session) Key {
	agent, id, _, _, _ := s.Agent()
	return Key{Agent: agent, ID: id}
}

// ContentsIdentifier may be implemented by a Session to identify where its
// contents come from, e.g. the path of a transcript file. Equal compares
// ContentsID values so that a session whose contents move, or become
// available, is reported as changed even if nothing else about it has.
type ContentsIdentifier interface {
	ContentsID() string
}

// ContentsID returns s's ContentsID if it implements ContentsIdentifier,
// and "" otherwise.
func ContentsID(s Session) string {
	if ci, ok := s.(ContentsIdentifier); ok {
		return ci.ContentsID()
	}
	return ""
}

// Equal reports whether a and b describe the same session in the same
// state, i.e. whether they are for the same Key, return the same values
// from Agent, State and Prompt and have the same ContentsID.
func Equal(a, b Session) bool {
	if ContentsID(a) != ContentsID(b) {
		return false
	}
	an, aid, av, as, ap := a.Agent()
	bn, bid, bv, bs, bp := b.Agent()
	if an != bn || aid != bid || av != bv || as != bs || ap != bp {
		return false
	}
	ast, ar, asd, aed := a.State()
	bst, br, bsd, bed := b.State()
	if ast != bst || ar != br || !asd.Equal(bsd) || !aed.Equal(bed) {
		return false
	}
	at, ad, aat := a.Prompt()
	bt, bd, bat := b.Prompt()
	return at == bt && ad == bd && aat.Equal(bat)
}
