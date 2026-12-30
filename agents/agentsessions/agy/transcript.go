// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package agy

import (
	"encoding/json"
	"strings"
	"time"

	"cloudeng.io/ai/agents/agentsessions"
	"cloudeng.io/logging/pagedlog"
)

type transcriptEntry struct {
	Type      string          `json:"type"`
	CreatedAt string          `json:"created_at"`
	Content   string          `json:"content"`
	Thinking  string          `json:"thinking"`
	Error     json.RawMessage `json:"error"`
	ToolCalls []struct {
		Name string          `json:"name"`
		Args json.RawMessage `json:"args"`
	} `json:"tool_calls"`
}

// DecodeTranscriptLine decodes a line of an Antigravity transcript as an
// agentsessions.Entry, for use with localfs.FileContents. It returns
// pagedlog.ErrSkip for checkpoints, conversation history summaries and
// lines with no content.
func DecodeTranscriptLine(line []byte) (agentsessions.Entry, error) {
	var tl transcriptEntry
	if err := json.Unmarshal(line, &tl); err != nil {
		return agentsessions.Entry{}, err
	}
	var e agentsessions.Entry
	switch tl.Type {
	case "CHECKPOINT", "CONVERSATION_HISTORY":
		return e, pagedlog.ErrSkip
	case "USER_INPUT":
		e.Kind, e.Text = agentsessions.EntryPrompt, extractUserRequestTag(tl.Content)
	case "PLANNER_RESPONSE":
		e.Kind, e.Text = decodePlannerResponse(tl)
	case "SYSTEM_MESSAGE":
		e.Kind, e.Text = agentsessions.EntrySystem, strings.TrimSpace(tl.Content)
	case "ERROR_MESSAGE":
		e.Kind, e.Text = agentsessions.EntrySystem, errorText(tl)
	case "GENERIC", "VIEW_FILE", "CODE_ACTION", "RUN_COMMAND", "GREP_SEARCH",
		"LIST_DIRECTORY", "SEARCH_WEB", "READ_URL_CONTENT":
		// GENERIC steps record the output of the tool calls that precede
		// them.
		e.Kind, e.Text = agentsessions.EntryToolResult, strings.TrimSpace(tl.Content)
	default:
		e.Kind, e.Text = agentsessions.EntryOther, strings.TrimSpace(tl.Content)
	}
	if e.Text == "" {
		return e, pagedlog.ErrSkip
	}
	if ts, err := time.Parse(time.RFC3339Nano, tl.CreatedAt); err == nil {
		e.Time = ts
	}
	return e, nil
}

func decodePlannerResponse(tl transcriptEntry) (agentsessions.EntryKind, string) {
	if len(tl.ToolCalls) > 0 {
		calls := make([]string, 0, len(tl.ToolCalls))
		for _, tc := range tl.ToolCalls {
			calls = append(calls, strings.TrimSpace(tc.Name+": "+string(tc.Args)))
		}
		return agentsessions.EntryToolCall, strings.Join(calls, "\n")
	}
	if c := strings.TrimSpace(tl.Content); c != "" {
		return agentsessions.EntryResponse, c
	}
	return agentsessions.EntryThinking, strings.TrimSpace(tl.Thinking)
}

func errorText(tl transcriptEntry) string {
	if c := strings.TrimSpace(tl.Content); c != "" {
		return c
	}
	var str string
	if err := json.Unmarshal(tl.Error, &str); err == nil {
		return strings.TrimSpace(str)
	}
	return strings.TrimSpace(string(tl.Error))
}
