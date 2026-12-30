// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

// Package sessionimpl provides helpers shared by the agentsessions collector
// implementations.
package sessionimpl

import (
	"encoding/json"
	"time"

	"cloudeng.io/ai/agents/agentsessions"
)

// MarshalSessionJSON encodes an agentsessions.Session into the standard JSON
// representation shared by session collectors.
func MarshalSessionJSON(s agentsessions.Session) ([]byte, error) {
	name, id, version, surface, pid := s.Agent()
	state, _, started, ended := s.State()
	prompt, dir, at := s.Prompt()
	return json.Marshal(struct {
		Agent          string                `json:"agent"`
		Surface        agentsessions.Surface `json:"surface"`
		SessionID      string                `json:"sessionId"`
		PID            int                   `json:"pid,omitempty"`
		State          string                `json:"state"`
		WorkingDir     string                `json:"workingDir"`
		LastPrompt     string                `json:"lastPrompt"`
		LastPromptTime time.Time             `json:"lastPromptTime"`
		StartedAt      time.Time             `json:"startedAt,omitzero"`
		EndedAt        time.Time             `json:"endedAt,omitzero"`
		Version        string                `json:"version,omitempty"`
	}{
		Agent:          name,
		Surface:        surface,
		SessionID:      id,
		PID:            pid,
		State:          state,
		WorkingDir:     dir,
		LastPrompt:     prompt,
		LastPromptTime: at,
		StartedAt:      started,
		EndedAt:        ended,
		Version:        version,
	})
}
