// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package dashboard

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// AgyCollector reads Antigravity (agy) history, presence locks, and transcripts.
type AgyCollector struct {
	sources []agySource
	lockFn  func(path string) (bool, error)
}

type agySource struct {
	dataDir     string
	surface     string
	history     incrementalJSONL
	historyByID map[string]agyHistoryEntry
}

type agyHistoryEntry struct {
	prompt    string
	timestamp time.Time
	startedAt time.Time
	workspace string
}

type agyHistoryLine struct {
	ConversationID string `json:"conversationId"`
	Display        string `json:"display"`
	Timestamp      int64  `json:"timestamp"`
	Workspace      string `json:"workspace"`
}

type agyTranscriptLine struct {
	Type      string `json:"type"`
	CreatedAt string `json:"created_at"`
	Content   string `json:"content"`
}

// NewAgyCollector creates an AgyCollector for the given data directories
// (defaulting to ~/.gemini/antigravity-cli with surface "cli").
func NewAgyCollector(dataDirs ...string) (*AgyCollector, error) {
	if len(dataDirs) == 0 {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, fmt.Errorf("cannot determine home directory: %w", err)
		}
		dataDirs = []string{filepath.Join(home, ".gemini", "antigravity-cli")}
	}
	sources := make([]agySource, 0, len(dataDirs))
	for _, dir := range dataDirs {
		surface := SurfaceCLI
		if strings.HasSuffix(dir, string(filepath.Separator)+"antigravity") {
			surface = SurfaceApp
		}
		sources = append(sources, agySource{
			dataDir:     dir,
			surface:     surface,
			history:     incrementalJSONL{path: filepath.Join(dir, "history.jsonl")},
			historyByID: make(map[string]agyHistoryEntry),
		})
	}
	return &AgyCollector{
		sources: sources,
		lockFn:  isLockHeld,
	}, nil
}

// Collect scans Antigravity state files and returns discovered sessions and any per-source errors.
func (c *AgyCollector) Collect() ([]Session, []SourceError) {
	var all []Session
	var errs []SourceError
	for i := range c.sources {
		sessions, srcErrs := c.collectSource(&c.sources[i])
		all = append(all, sessions...)
		errs = append(errs, srcErrs...)
	}
	return all, errs
}

func (c *AgyCollector) collectSource(src *agySource) ([]Session, []SourceError) {
	var errs []SourceError
	if err := readAgyHistory(src); err != nil {
		errs = append(errs, SourceError{Source: src.history.path, Err: err.Error()})
	}

	activeIDs, lockErrs := c.probePresenceLocks(src.dataDir)
	errs = append(errs, lockErrs...)

	byID := make(map[string]Session, len(src.historyByID))
	for cid, h := range src.historyByID {
		state := StateEnded
		var endedAt time.Time
		if activeIDs[cid] {
			state = StateActive
		} else {
			endedAt = h.timestamp
		}
		byID[cid] = Session{
			Agent:          AgentAgy,
			Surface:        src.surface,
			SessionID:      cid,
			State:          state,
			WorkingDir:     h.workspace,
			LastPrompt:     h.prompt,
			LastPromptTime: h.timestamp,
			StartedAt:      h.startedAt,
			EndedAt:        endedAt,
		}
	}

	// Fallback to transcript for active conversations that have no history entry.
	for cid := range activeIDs {
		if _, ok := byID[cid]; ok {
			continue
		}
		prompt, ts := readAgyTranscriptFallback(src.dataDir, cid)
		byID[cid] = Session{
			Agent:          AgentAgy,
			Surface:        src.surface,
			SessionID:      cid,
			State:          StateActive,
			LastPrompt:     prompt,
			LastPromptTime: ts,
			StartedAt:      ts,
		}
	}

	out := make([]Session, 0, len(byID))
	for _, s := range byID {
		out = append(out, s)
	}
	return out, errs
}

func readAgyHistory(src *agySource) error {
	return src.history.readAppended(
		func() { clear(src.historyByID) },
		func(line []byte) {
			var h agyHistoryLine
			if err := json.Unmarshal(line, &h); err != nil || h.ConversationID == "" {
				return
			}
			ts := time.UnixMilli(h.Timestamp)
			prev, ok := src.historyByID[h.ConversationID]
			started := earliestTime(prev.startedAt, ts)
			if ok && ts.Before(prev.timestamp) {
				prev.startedAt = started
				src.historyByID[h.ConversationID] = prev
				return
			}
			ws := h.Workspace
			if ws == "" {
				ws = prev.workspace
			}
			src.historyByID[h.ConversationID] = agyHistoryEntry{
				prompt:    strings.TrimSpace(h.Display),
				timestamp: ts,
				startedAt: started,
				workspace: ws,
			}
		},
	)
}

func (c *AgyCollector) probePresenceLocks(dataDir string) (map[string]bool, []SourceError) {
	presDir := filepath.Join(dataDir, "presence")
	entries, err := os.ReadDir(presDir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, []SourceError{{Source: presDir, Err: err.Error()}}
	}
	active := make(map[string]bool)
	var errs []SourceError
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".lock" {
			continue
		}
		p := filepath.Join(presDir, e.Name())
		held, err := c.lockFn(p)
		if err != nil {
			errs = append(errs, SourceError{Source: p, Err: err.Error()})
			continue
		}
		if held {
			cid := strings.TrimSuffix(e.Name(), ".lock")
			active[cid] = true
		}
	}
	return active, errs
}

func readAgyTranscriptFallback(dataDir, cid string) (string, time.Time) {
	p := filepath.Join(dataDir, "brain", cid, ".system_generated", "logs", "transcript.jsonl")
	var (
		prompt string
		ts     time.Time
	)
	_ = tailJSONLReverse(p, func(line []byte) bool {
		var tl agyTranscriptLine
		if err := json.Unmarshal(line, &tl); err != nil {
			return false
		}
		if tl.Type != "USER_INPUT" {
			return false
		}
		prompt = extractUserRequestTag(tl.Content)
		if parsed, err := time.Parse(time.RFC3339Nano, tl.CreatedAt); err == nil {
			ts = parsed
		}
		return prompt != ""
	})
	return prompt, ts
}

func extractUserRequestTag(content string) string {
	const openTag = "<USER_REQUEST>"
	const closeTag = "</USER_REQUEST>"
	start := strings.Index(content, openTag)
	if start == -1 {
		return strings.TrimSpace(content)
	}
	rest := content[start+len(openTag):]
	if end := strings.Index(rest, closeTag); end != -1 {
		return strings.TrimSpace(rest[:end])
	}
	return strings.TrimSpace(rest)
}
