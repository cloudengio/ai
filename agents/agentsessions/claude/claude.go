// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

// Package claude implements agentsessions.Collector for Claude Code.
package claude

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
const AgentName = "claude"

// Session represents a Claude Code session.
type Session struct {
	agentsessions.SessionInfo
}

// Collector reads Claude Code session, history, and transcript files.
type Collector struct {
	baseDir         string
	history         *agentsessions.IncrementalJSONL
	historyByID     map[string]historyEntry
	transcriptIndex map[string]string
	transcriptCache map[string]cachedTranscript
	isAliveFn       func(pid int, procStart string) bool
}

type historyEntry struct {
	prompt     string
	timestamp  time.Time
	startedAt  time.Time
	workingDir string
}

type cachedTranscript struct {
	mtime      time.Time
	size       int64
	prompt     string
	timestamp  time.Time
	workingDir string
	surface    agentsessions.Surface
	version    string
}

// New creates a Collector rooted at baseDir (defaults to ~/.claude).
func New(baseDir string) (*Collector, error) {
	if baseDir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, fmt.Errorf("cannot determine home directory: %w", err)
		}
		baseDir = filepath.Join(home, ".claude")
	}
	return &Collector{
		baseDir:         baseDir,
		history:         agentsessions.NewIncrementalJSONL(filepath.Join(baseDir, "history.jsonl")),
		historyByID:     make(map[string]historyEntry),
		transcriptIndex: make(map[string]string),
		transcriptCache: make(map[string]cachedTranscript),
		isAliveFn:       agentsessions.IsProcessAlive,
	}, nil
}

// Name returns AgentName ("claude").
func (c *Collector) Name() string { return AgentName }

// Surfaces returns the surfaces supported by Claude Code.
func (c *Collector) Surfaces() []agentsessions.Surface {
	return []agentsessions.Surface{agentsessions.SurfaceCLI, agentsessions.SurfaceVSCode}
}

// WatchPaths returns the Claude state directories and files to watch.
func (c *Collector) WatchPaths() []string {
	paths := []string{
		c.baseDir,
		filepath.Join(c.baseDir, "sessions"),
		filepath.Join(c.baseDir, "history.jsonl"),
		filepath.Join(c.baseDir, "projects"),
	}
	if entries, err := os.ReadDir(filepath.Join(c.baseDir, "projects")); err == nil {
		for _, e := range entries {
			if e.IsDir() {
				paths = append(paths, filepath.Join(c.baseDir, "projects", e.Name()))
			}
		}
	}
	return paths
}

type sessionFile struct {
	PID        int    `json:"pid"`
	ProcStart  string `json:"procStart"`
	SessionID  string `json:"sessionId"`
	CWD        string `json:"cwd"`
	StartedAt  int64  `json:"startedAt"`
	Entrypoint string `json:"entrypoint"`
	Status     string `json:"status"`
	UpdatedAt  int64  `json:"updatedAt"`
	Version    string `json:"version"`
}

type historyLine struct {
	Display        string                     `json:"display"`
	PastedContents map[string]json.RawMessage `json:"pastedContents"`
	Project        string                     `json:"project"`
	SessionID      string                     `json:"sessionId"`
	Timestamp      int64                      `json:"timestamp"`
}

type transcriptLine struct {
	Type       string          `json:"type"`
	Timestamp  string          `json:"timestamp"`
	CWD        string          `json:"cwd"`
	Entrypoint string          `json:"entrypoint"`
	SessionID  string          `json:"sessionId"`
	Version    string          `json:"version"`
	Message    json.RawMessage `json:"message"`
}

// Collect scans Claude state files, applying f at the lowest level, and returns
// matching sessions and any per-source errors.
func (c *Collector) Collect(f agentsessions.Filter) ([]agentsessions.Session, []agentsessions.SourceError) {
	if len(f.Agents) > 0 && !slices.Contains(f.Agents, AgentName) {
		return nil, nil
	}
	if len(f.Surfaces) > 0 && !slices.ContainsFunc(c.Surfaces(), func(s agentsessions.Surface) bool {
		return slices.Contains(f.Surfaces, s)
	}) {
		return nil, nil
	}

	var errs []agentsessions.SourceError
	if err := c.readHistory(); err != nil {
		errs = append(errs, agentsessions.SourceError{Source: c.history.Path(), Err: err.Error()})
	}
	c.refreshTranscriptIndex()

	running, exited, runErrs := c.readSessionFiles()
	errs = append(errs, runErrs...)

	byID := make(map[string]Session, len(c.historyByID))
	for sid, h := range c.historyByID {
		byID[sid] = Session{
			SessionInfo: agentsessions.SessionInfo{
				AgentName:    AgentName,
				SurfaceType:  agentsessions.SurfaceCLI,
				ID:           sid,
				SessionState: agentsessions.StateEnded,
				Dir:          h.workingDir,
				Prompt:       h.prompt,
				PromptTime:   h.timestamp,
				Start:        h.startedAt,
				End:          h.timestamp,
			},
		}
	}

	for sid, r := range exited {
		if _, isLive := running[sid]; isLive {
			continue
		}
		byID[sid] = applySessionFile(byID[sid], sid, r, false)
	}
	for sid, r := range running {
		byID[sid] = applySessionFile(byID[sid], sid, r, true)
	}

	errs = append(errs, c.mergeTranscripts(byID)...)

	now := time.Now()
	out := make([]agentsessions.Session, 0, len(byID))
	for _, s := range byID {
		if agentsessions.MatchesFilter(s, f, now) {
			out = append(out, s)
		}
	}
	return out, errs
}

func applySessionFile(s Session, sid string, r sessionFile, isLive bool) Session {
	s.AgentName = AgentName
	s.ID = sid
	s.SurfaceType = claudeSurface(r.Entrypoint)
	if r.CWD != "" {
		s.Dir = r.CWD
	}
	if r.Version != "" {
		s.AgentVersion = r.Version
	}
	if r.StartedAt > 0 {
		s.Start = agentsessions.EarliestTime(s.Start, time.UnixMilli(r.StartedAt))
	}
	if s.PromptTime.IsZero() && r.StartedAt > 0 {
		s.PromptTime = time.UnixMilli(r.StartedAt)
	}
	if isLive {
		s.ProcessID = r.PID
		s.SessionState = claudeState(r.Status)
		s.End = time.Time{}
		return s
	}
	s.SessionState = agentsessions.StateEnded
	if r.UpdatedAt > 0 {
		s.End = agentsessions.LatestTime(s.End, time.UnixMilli(r.UpdatedAt))
	}
	s.End = agentsessions.LatestTime(s.End, s.PromptTime)
	return s
}

func (c *Collector) mergeTranscripts(byID map[string]Session) []agentsessions.SourceError {
	var errs []agentsessions.SourceError
	// Enrich from transcripts when missing prompt/surface or when transcript is newer.
	for sid, path := range c.transcriptIndex {
		s, exists := byID[sid]
		info, err := os.Stat(path)
		if err != nil {
			continue
		}
		needTranscript := !exists || s.Prompt == "" || s.SurfaceType == agentsessions.SurfaceCLI || info.ModTime().After(s.PromptTime)
		if !needTranscript {
			continue
		}
		tr, err := c.readTranscriptSummary(path, info)
		if err != nil {
			errs = append(errs, agentsessions.SourceError{Source: path, Err: err.Error()})
			continue
		}
		if !exists {
			s = Session{
				SessionInfo: agentsessions.SessionInfo{
					AgentName:    AgentName,
					SurfaceType:  agentsessions.SurfaceCLI,
					ID:           sid,
					SessionState: agentsessions.StateEnded,
				},
			}
		}
		applyTranscriptSummary(&s, tr)
		byID[sid] = s
	}
	return errs
}

func applyTranscriptSummary(s *Session, tr cachedTranscript) {
	if tr.surface != "" {
		s.SurfaceType = tr.surface
	}
	if s.Dir == "" && tr.workingDir != "" {
		s.Dir = tr.workingDir
	}
	if s.AgentVersion == "" && tr.version != "" {
		s.AgentVersion = tr.version
	}
	if tr.prompt != "" && (s.Prompt == "" || tr.timestamp.After(s.PromptTime)) {
		s.Prompt = tr.prompt
		if !tr.timestamp.IsZero() {
			s.PromptTime = tr.timestamp
		}
	}
	if !tr.timestamp.IsZero() {
		s.Start = agentsessions.EarliestTime(s.Start, tr.timestamp)
		if !s.IsRunning() {
			s.End = agentsessions.LatestTime(s.End, tr.timestamp)
		}
	}
}

func (c *Collector) readHistory() error {
	return c.history.ReadAppended(
		func() { clear(c.historyByID) },
		func(line []byte) {
			var h historyLine
			if err := json.Unmarshal(line, &h); err != nil || h.SessionID == "" {
				return
			}
			ts := time.UnixMilli(h.Timestamp)
			prev, ok := c.historyByID[h.SessionID]
			started := agentsessions.EarliestTime(prev.startedAt, ts)
			if ok && ts.Before(prev.timestamp) {
				prev.startedAt = started
				c.historyByID[h.SessionID] = prev
				return
			}
			prompt := formatPrompt(h.Display, h.PastedContents)
			dir := h.Project
			if dir == "" {
				dir = prev.workingDir
			}
			c.historyByID[h.SessionID] = historyEntry{
				prompt:     prompt,
				timestamp:  ts,
				startedAt:  started,
				workingDir: dir,
			}
		},
	)
}

func formatPrompt(display string, pasted map[string]json.RawMessage) string {
	disp := strings.TrimSpace(display)
	if len(pasted) == 0 || !strings.Contains(disp, "[Pasted text") {
		return disp
	}
	for _, raw := range pasted {
		var obj struct {
			Content string `json:"content"`
		}
		if err := json.Unmarshal(raw, &obj); err == nil && obj.Content != "" {
			snippet := agentsessions.TruncateRunes(strings.TrimSpace(obj.Content), 120)
			return disp + " " + snippet
		}
	}
	return disp
}

func (c *Collector) readSessionFiles() (running, exited map[string]sessionFile, errs []agentsessions.SourceError) {
	sessDir := filepath.Join(c.baseDir, "sessions")
	entries, err := os.ReadDir(sessDir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil, nil
		}
		return nil, nil, []agentsessions.SourceError{{Source: sessDir, Err: err.Error()}}
	}
	running = make(map[string]sessionFile)
	exited = make(map[string]sessionFile)
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".json" {
			continue
		}
		p := filepath.Join(sessDir, e.Name())
		data, err := os.ReadFile(p) //#nosec G304 -- reading local session file
		if err != nil {
			errs = append(errs, agentsessions.SourceError{Source: p, Err: err.Error()})
			continue
		}
		var sf sessionFile
		if err := json.Unmarshal(data, &sf); err != nil {
			errs = append(errs, agentsessions.SourceError{Source: p, Err: err.Error()})
			continue
		}
		if sf.SessionID == "" {
			continue
		}
		if c.isAliveFn(sf.PID, sf.ProcStart) {
			running[sf.SessionID] = sf
			continue
		}
		if prev, ok := exited[sf.SessionID]; !ok || sf.UpdatedAt > prev.UpdatedAt {
			exited[sf.SessionID] = sf
		}
	}
	return running, exited, errs
}

func (c *Collector) refreshTranscriptIndex() {
	clear(c.transcriptIndex)
	projectsDir := filepath.Join(c.baseDir, "projects")
	projEntries, err := os.ReadDir(projectsDir)
	if err != nil {
		return
	}
	for _, pe := range projEntries {
		if !pe.IsDir() {
			continue
		}
		sub := filepath.Join(projectsDir, pe.Name())
		files, err := os.ReadDir(sub)
		if err != nil {
			continue
		}
		for _, f := range files {
			if f.IsDir() || filepath.Ext(f.Name()) != ".jsonl" {
				continue
			}
			sid := strings.TrimSuffix(f.Name(), ".jsonl")
			c.transcriptIndex[sid] = filepath.Join(sub, f.Name())
		}
	}
}

func (c *Collector) readTranscriptSummary(path string, info os.FileInfo) (cachedTranscript, error) {
	if cached, ok := c.transcriptCache[path]; ok {
		if cached.mtime.Equal(info.ModTime()) && cached.size == info.Size() {
			return cached, nil
		}
	}
	var out cachedTranscript
	out.mtime = info.ModTime()
	out.size = info.Size()

	err := agentsessions.TailJSONLReverse(path, func(line []byte) bool {
		var tl transcriptLine
		if err := json.Unmarshal(line, &tl); err != nil {
			return false
		}
		if tl.Entrypoint != "" && out.surface == "" {
			out.surface = claudeSurface(tl.Entrypoint)
		}
		if tl.CWD != "" && out.workingDir == "" {
			out.workingDir = tl.CWD
		}
		if tl.Version != "" && out.version == "" {
			out.version = tl.Version
		}
		if tl.Type != "user" {
			return false
		}
		text := extractUserText(tl.Message)
		if text == "" {
			return false
		}
		out.prompt = text
		if ts, err := time.Parse(time.RFC3339Nano, tl.Timestamp); err == nil {
			out.timestamp = ts
		}
		return true
	})
	if err != nil {
		return cachedTranscript{}, err
	}
	c.transcriptCache[path] = out
	return out, nil
}

func extractUserText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var msg struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	}
	if err := json.Unmarshal(raw, &msg); err != nil {
		return ""
	}
	var str string
	if err := json.Unmarshal(msg.Content, &str); err == nil {
		return strings.TrimSpace(str)
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if err := json.Unmarshal(msg.Content, &parts); err == nil {
		for _, p := range parts {
			if p.Type == "text" && strings.TrimSpace(p.Text) != "" {
				return strings.TrimSpace(p.Text)
			}
		}
	}
	return ""
}

func claudeSurface(entrypoint string) agentsessions.Surface {
	if entrypoint == "claude-vscode" {
		return agentsessions.SurfaceVSCode
	}
	return agentsessions.SurfaceCLI
}

func claudeState(status string) string {
	switch status {
	case agentsessions.StateBusy:
		return agentsessions.StateBusy
	default:
		return agentsessions.StateIdle
	}
}
