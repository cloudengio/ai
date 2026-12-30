// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package agentsessions_test

import (
	"encoding/json"
	"testing"
	"time"

	"cloudeng.io/ai/agents/agentsessions"
	"cloudeng.io/cmdutil/flags"
)

type testSession struct {
	agent   string
	id      string
	surface agentsessions.Surface
	state   string
	prompt  string
	dir     string
	at      time.Time
	started time.Time
	ended   time.Time
}

func (s testSession) Agent() (name, id, version string, surface agentsessions.Surface, pid int) {
	return s.agent, s.id, "", s.surface, 0
}

func (s testSession) State() (state string, running bool, started, ended time.Time) {
	running = s.state == agentsessions.StateBusy || s.state == agentsessions.StateIdle || s.state == agentsessions.StateActive
	return s.state, running, s.started, s.ended
}

func (s testSession) Prompt() (text, dir string, at time.Time) {
	return s.prompt, s.dir, s.at
}

func (s testSession) Contents() agentsessions.Contents { return agentsessions.NoContents{} }

func (s testSession) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Agent     string `json:"agent"`
		SessionID string `json:"sessionId"`
	}{Agent: s.agent, SessionID: s.id})
}

func sessionID(s agentsessions.Session) string {
	_, id, _, _, _ := s.Agent()
	return id
}

func TestFilterAndSort(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	sessions := []agentsessions.Session{
		testSession{
			agent:   "alpha",
			surface: "vscode",
			id:      "old-active",
			state:   agentsessions.StateIdle,
			at:      now.Add(-48 * time.Hour),
			started: now.Add(-48 * time.Hour),
		},
		testSession{
			agent:   "alpha",
			surface: "cli",
			id:      "old-ended",
			state:   agentsessions.StateEnded,
			at:      now.Add(-48 * time.Hour),
			started: now.Add(-49 * time.Hour),
			ended:   now.Add(-48 * time.Hour),
		},
		testSession{
			agent:   "beta",
			surface: "cli",
			id:      "recent",
			state:   agentsessions.StateEnded,
			at:      now.Add(-1 * time.Hour),
			started: now.Add(-2 * time.Hour),
			ended:   now.Add(-1 * time.Hour),
		},
	}

	gotDefault := agentsessions.FilterAndSort(sessions, agentsessions.Filter{}, now)
	if len(gotDefault) != 1 || sessionID(gotDefault[0]) != "old-active" {
		t.Fatalf("expected only active session by default, got %+v", gotDefault)
	}

	got := agentsessions.FilterAndSort(sessions, agentsessions.Filter{IncludeEnded: true, Since: 24 * time.Hour}, now)
	if len(got) != 2 || sessionID(got[0]) != "recent" || sessionID(got[1]) != "old-active" {
		t.Fatalf("unexpected IncludeEnded+Since result: %+v", got)
	}

	gotSurfaces := agentsessions.FilterAndSort(sessions, agentsessions.Filter{
		IncludeEnded: true,
		Surfaces:     []agentsessions.Surface{"vscode"},
	}, now)
	if len(gotSurfaces) != 1 || sessionID(gotSurfaces[0]) != "old-active" {
		t.Fatalf("unexpected Surfaces=[vscode] result: %+v", gotSurfaces)
	}

	gotBeta := agentsessions.FilterAndSort(sessions, agentsessions.Filter{IncludeEnded: true, Agents: []string{"beta"}}, now)
	if len(gotBeta) != 1 || sessionID(gotBeta[0]) != "recent" {
		t.Fatalf("unexpected Agents=[beta] result: %+v", gotBeta)
	}
	gotBoth := agentsessions.FilterAndSort(sessions, agentsessions.Filter{IncludeEnded: true, Agents: []string{"alpha", "beta"}}, now)
	if len(gotBoth) != 3 {
		t.Fatalf("unexpected Agents=[alpha,beta] result: %+v", gotBoth)
	}
}

func TestFilterTimeIntervals(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	sessions := []agentsessions.Session{
		testSession{
			agent:   "alpha",
			surface: "cli",
			id:      "old-ended",
			state:   agentsessions.StateEnded,
			at:      now.Add(-48 * time.Hour),
			started: now.Add(-49 * time.Hour),
			ended:   now.Add(-48 * time.Hour),
		},
		testSession{
			agent:   "beta",
			surface: "cli",
			id:      "recent",
			state:   agentsessions.StateEnded,
			at:      now.Add(-1 * time.Hour),
			started: now.Add(-2 * time.Hour),
			ended:   now.Add(-1 * time.Hour),
		},
	}

	var startedIV flags.TimeInterval
	if err := startedIV.Set("2026-12-22.."); err != nil {
		t.Fatal(err)
	}
	gotStarted := agentsessions.FilterAndSort(sessions, agentsessions.Filter{IncludeEnded: true, Started: startedIV}, now)
	if len(gotStarted) != 1 || sessionID(gotStarted[0]) != "recent" {
		t.Fatalf("unexpected Started interval result: %+v", gotStarted)
	}

	var endedIV flags.TimeInterval
	if err := endedIV.Set("2026-12-20..2026-12-20"); err != nil {
		t.Fatal(err)
	}
	gotEnded := agentsessions.FilterAndSort(sessions, agentsessions.Filter{Ended: endedIV}, now)
	if len(gotEnded) != 1 || sessionID(gotEnded[0]) != "old-ended" {
		t.Fatalf("unexpected Ended interval result: %+v", gotEnded)
	}
}
