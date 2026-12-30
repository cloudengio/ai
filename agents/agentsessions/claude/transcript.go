// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package claude

import (
	"encoding/json"
	"strings"
	"time"

	"cloudeng.io/ai/agents/agentsessions"
	"cloudeng.io/logging/pagedlog"
)

type contentPart struct {
	Type     string          `json:"type"`
	Text     string          `json:"text"`
	Thinking string          `json:"thinking"`
	Name     string          `json:"name"`
	Input    json.RawMessage `json:"input"`
	Content  json.RawMessage `json:"content"`
}

type transcriptEntry struct {
	Type      string          `json:"type"`
	Timestamp string          `json:"timestamp"`
	Content   json.RawMessage `json:"content"`
	Message   struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

// DecodeTranscriptLine decodes a line of a Claude Code transcript as an
// agentsessions.Entry, for use with localfs.FileContents. It returns
// pagedlog.ErrSkip for lines that record neither a message nor a tool call
// or result, such as metadata and API request records.
func DecodeTranscriptLine(line []byte) (agentsessions.Entry, error) {
	var tl transcriptEntry
	if err := json.Unmarshal(line, &tl); err != nil {
		return agentsessions.Entry{}, err
	}
	var e agentsessions.Entry
	switch tl.Type {
	case "user":
		e.Kind, e.Text = decodeUser(tl.Message.Content)
	case "assistant":
		e.Kind, e.Text = decodeAssistant(tl.Message.Content)
	case "system":
		e.Kind, e.Text = agentsessions.EntrySystem, textOf(tl.Content)
	}
	if e.Text == "" {
		return e, pagedlog.ErrSkip
	}
	if ts, err := time.Parse(time.RFC3339Nano, tl.Timestamp); err == nil {
		e.Time = ts
	}
	return e, nil
}

// textOf returns raw as a string if it is one, or the text of its text
// parts if it is an array of them.
func textOf(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var str string
	if err := json.Unmarshal(raw, &str); err == nil {
		return strings.TrimSpace(str)
	}
	var parts []contentPart
	if err := json.Unmarshal(raw, &parts); err != nil {
		return ""
	}
	texts := make([]string, 0, len(parts))
	for _, p := range parts {
		if p.Type == "text" {
			if t := strings.TrimSpace(p.Text); t != "" {
				texts = append(texts, t)
			}
		}
	}
	return strings.Join(texts, "\n")
}

func parts(raw json.RawMessage) []contentPart {
	var parts []contentPart
	if err := json.Unmarshal(raw, &parts); err != nil {
		return nil
	}
	return parts
}

func decodeUser(raw json.RawMessage) (agentsessions.EntryKind, string) {
	var results []string
	for _, p := range parts(raw) {
		if p.Type == "tool_result" {
			if t := textOf(p.Content); t != "" {
				results = append(results, t)
			}
		}
	}
	if len(results) > 0 {
		return agentsessions.EntryToolResult, strings.Join(results, "\n")
	}
	return agentsessions.EntryPrompt, textOf(raw)
}

func decodeAssistant(raw json.RawMessage) (agentsessions.EntryKind, string) {
	var calls, texts, thoughts []string
	for _, p := range parts(raw) {
		switch p.Type {
		case "tool_use":
			calls = append(calls, strings.TrimSpace(p.Name+": "+string(p.Input)))
		case "text":
			if t := strings.TrimSpace(p.Text); t != "" {
				texts = append(texts, t)
			}
		case "thinking":
			if t := strings.TrimSpace(p.Thinking); t != "" {
				thoughts = append(thoughts, t)
			}
		}
	}
	switch {
	case len(calls) > 0:
		return agentsessions.EntryToolCall, strings.Join(calls, "\n")
	case len(texts) > 0:
		return agentsessions.EntryResponse, strings.Join(texts, "\n")
	default:
		return agentsessions.EntryThinking, strings.Join(thoughts, "\n")
	}
}
