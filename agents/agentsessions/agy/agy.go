// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

// Package agy implements agentsessions.Collector for Antigravity (agy).
package agy

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"cloudeng.io/ai/agents/agentsessions"
)

// AgentName is the identifier returned by Collector.Name.
const AgentName = "agy"

// Session represents an Antigravity (agy) session.
type Session struct {
	agentsessions.SessionInfo
}

// Collector reads Antigravity (agy) history, presence locks, and transcripts.
type Collector struct {
	sources  []source
	surfaces []agentsessions.Surface
	lockFn   func(path string) (bool, error)
}

type source struct {
	dataDir     string
	surface     agentsessions.Surface
	history     *agentsessions.IncrementalJSONL
	historyByID map[string]historyEntry
}

type historyEntry struct {
	prompt    string
	timestamp time.Time
	startedAt time.Time
	workspace string
}

type historyLine struct {
	ConversationID string `json:"conversationId"`
	Display        string `json:"display"`
	Timestamp      int64  `json:"timestamp"`
	Workspace      string `json:"workspace"`
}

type transcriptLine struct {
	Type      string `json:"type"`
	CreatedAt string `json:"created_at"`
	Content   string `json:"content"`
}

// New creates a Collector for the given data directories (defaulting to
// ~/.gemini/antigravity-cli with surface "cli").
func New(dataDirs ...string) (*Collector, error) {
	if len(dataDirs) == 0 {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, fmt.Errorf("cannot determine home directory: %w", err)
		}
		dataDirs = []string{filepath.Join(home, ".gemini", "antigravity-cli")}
	}
	sources := make([]source, 0, len(dataDirs))
	var surfaces []agentsessions.Surface
	for _, dir := range dataDirs {
		surface := agentsessions.SurfaceCLI
		if strings.HasSuffix(dir, string(filepath.Separator)+"antigravity") {
			surface = agentsessions.SurfaceApp
		}
		if !slices.Contains(surfaces, surface) {
			surfaces = append(surfaces, surface)
		}
		sources = append(sources, source{
			dataDir:     dir,
			surface:     surface,
			history:     agentsessions.NewIncrementalJSONL(filepath.Join(dir, "history.jsonl")),
			historyByID: make(map[string]historyEntry),
		})
	}
	return &Collector{
		sources:  sources,
		surfaces: surfaces,
		lockFn:   agentsessions.IsLockHeld,
	}, nil
}

// Name returns AgentName ("agy").
func (c *Collector) Name() string { return AgentName }

// Surfaces returns the surfaces configured for this collector.
func (c *Collector) Surfaces() []agentsessions.Surface {
	return slices.Clone(c.surfaces)
}

// WatchPaths returns the Antigravity data directories and files to watch.
func (c *Collector) WatchPaths() []string {
	paths := make([]string, 0, len(c.sources)*3)
	for _, src := range c.sources {
		paths = append(paths,
			src.dataDir,
			filepath.Join(src.dataDir, "history.jsonl"),
			filepath.Join(src.dataDir, "presence"),
		)
	}
	return paths
}

// Collect scans Antigravity state files, applying f at the lowest level, and
// returns matching sessions and any per-source errors.
func (c *Collector) Collect(f agentsessions.Filter) ([]agentsessions.Session, []agentsessions.SourceError) {
	if len(f.Agents) > 0 && !slices.Contains(f.Agents, AgentName) {
		return nil, nil
	}
	now := time.Now()
	var all []agentsessions.Session
	var errs []agentsessions.SourceError
	for i := range c.sources {
		if len(f.Surfaces) > 0 && !slices.Contains(f.Surfaces, c.sources[i].surface) {
			continue
		}
		sessions, srcErrs := c.collectSource(&c.sources[i], f, now)
		all = append(all, sessions...)
		errs = append(errs, srcErrs...)
	}
	return all, errs
}

func (c *Collector) collectSource(src *source, f agentsessions.Filter, now time.Time) ([]agentsessions.Session, []agentsessions.SourceError) {
	var errs []agentsessions.SourceError
	if err := readHistory(src); err != nil {
		errs = append(errs, agentsessions.SourceError{Source: src.history.Path(), Err: err.Error()})
	}

	activeIDs, lockErrs := c.probePresenceLocks(src.dataDir)
	errs = append(errs, lockErrs...)

	byID := make(map[string]Session, len(src.historyByID))
	for cid, h := range src.historyByID {
		state := agentsessions.StateEnded
		var endedAt time.Time
		if activeIDs[cid] {
			state = agentsessions.StateActive
		} else {
			endedAt = h.timestamp
		}
		byID[cid] = Session{
			SessionInfo: agentsessions.SessionInfo{
				AgentName:    AgentName,
				SurfaceType:  src.surface,
				ID:           cid,
				SessionState: state,
				Dir:          h.workspace,
				Prompt:       h.prompt,
				PromptTime:   h.timestamp,
				Start:        h.startedAt,
				End:          endedAt,
			},
		}
	}

	// Fallback to transcript for active conversations that have no history entry.
	for cid := range activeIDs {
		if _, ok := byID[cid]; ok {
			continue
		}
		prompt, ts := readTranscriptFallback(src.dataDir, cid)
		byID[cid] = Session{
			SessionInfo: agentsessions.SessionInfo{
				AgentName:    AgentName,
				SurfaceType:  src.surface,
				ID:           cid,
				SessionState: agentsessions.StateActive,
				Prompt:       prompt,
				PromptTime:   ts,
				Start:        ts,
			},
		}
	}

	out := make([]agentsessions.Session, 0, len(byID))
	for _, s := range byID {
		if agentsessions.MatchesFilter(s, f, now) {
			out = append(out, s)
		}
	}
	return out, errs
}

func readHistory(src *source) error {
	return src.history.ReadAppended(
		func() { clear(src.historyByID) },
		func(line []byte) {
			var h historyLine
			if err := json.Unmarshal(line, &h); err != nil || h.ConversationID == "" {
				return
			}
			ts := time.UnixMilli(h.Timestamp)
			prev, ok := src.historyByID[h.ConversationID]
			started := agentsessions.EarliestTime(prev.startedAt, ts)
			if ok && ts.Before(prev.timestamp) {
				prev.startedAt = started
				src.historyByID[h.ConversationID] = prev
				return
			}
			ws := h.Workspace
			if ws == "" {
				ws = prev.workspace
			}
			src.historyByID[h.ConversationID] = historyEntry{
				prompt:    strings.TrimSpace(h.Display),
				timestamp: ts,
				startedAt: started,
				workspace: ws,
			}
		},
	)
}

func (c *Collector) probePresenceLocks(dataDir string) (map[string]bool, []agentsessions.SourceError) {
	presDir := filepath.Join(dataDir, "presence")
	entries, err := os.ReadDir(presDir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, []agentsessions.SourceError{{Source: presDir, Err: err.Error()}}
	}
	active := make(map[string]bool)
	var errs []agentsessions.SourceError
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".lock" {
			continue
		}
		p := filepath.Join(presDir, e.Name())
		held, err := c.lockFn(p)
		if err != nil {
			errs = append(errs, agentsessions.SourceError{Source: p, Err: err.Error()})
			continue
		}
		if held {
			cid := strings.TrimSuffix(e.Name(), ".lock")
			active[cid] = true
		}
	}
	return active, errs
}

func readTranscriptFallback(dataDir, cid string) (string, time.Time) {
	p := filepath.Join(dataDir, "brain", cid, ".system_generated", "logs", "transcript.jsonl")
	var (
		prompt string
		ts     time.Time
	)
	_ = agentsessions.TailJSONLReverse(p, func(line []byte) bool {
		var tl transcriptLine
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
