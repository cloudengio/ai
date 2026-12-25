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

// ClaudeCollector reads Claude Code session, history, and transcript files.
type ClaudeCollector struct {
	baseDir         string
	history         incrementalJSONL
	historyByID     map[string]claudeHistoryEntry
	transcriptIndex map[string]string
	transcriptCache map[string]cachedTranscript
	isAliveFn       func(pid int, procStart string) bool
}

type claudeHistoryEntry struct {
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
	surface    string
	version    string
}

// NewClaudeCollector creates a ClaudeCollector rooted at baseDir (defaults to ~/.claude).
func NewClaudeCollector(baseDir string) (*ClaudeCollector, error) {
	if baseDir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, fmt.Errorf("cannot determine home directory: %w", err)
		}
		baseDir = filepath.Join(home, ".claude")
	}
	return &ClaudeCollector{
		baseDir:         baseDir,
		history:         incrementalJSONL{path: filepath.Join(baseDir, "history.jsonl")},
		historyByID:     make(map[string]claudeHistoryEntry),
		transcriptIndex: make(map[string]string),
		transcriptCache: make(map[string]cachedTranscript),
		isAliveFn:       isProcessAlive,
	}, nil
}

type claudeSessionFile struct {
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

type claudeHistoryLine struct {
	Display        string                     `json:"display"`
	PastedContents map[string]json.RawMessage `json:"pastedContents"`
	Project        string                     `json:"project"`
	SessionID      string                     `json:"sessionId"`
	Timestamp      int64                      `json:"timestamp"`
}

type claudeTranscriptLine struct {
	Type       string          `json:"type"`
	Timestamp  string          `json:"timestamp"`
	CWD        string          `json:"cwd"`
	Entrypoint string          `json:"entrypoint"`
	SessionID  string          `json:"sessionId"`
	Version    string          `json:"version"`
	Message    json.RawMessage `json:"message"`
}

// Collect scans Claude state files and returns discovered sessions and any per-source errors.
func (c *ClaudeCollector) Collect() ([]Session, []SourceError) {
	var errs []SourceError

	if err := c.readHistory(); err != nil {
		errs = append(errs, SourceError{Source: c.history.path, Err: err.Error()})
	}
	c.refreshTranscriptIndex()

	running, exited, runErrs := c.readSessionFiles()
	errs = append(errs, runErrs...)

	byID := make(map[string]Session, len(c.historyByID))
	for sid, h := range c.historyByID {
		byID[sid] = Session{
			Agent:          AgentClaude,
			Surface:        SurfaceCLI,
			SessionID:      sid,
			State:          StateEnded,
			WorkingDir:     h.workingDir,
			LastPrompt:     h.prompt,
			LastPromptTime: h.timestamp,
			StartedAt:      h.startedAt,
			EndedAt:        h.timestamp,
		}
	}

	for sid, r := range exited {
		if _, isLive := running[sid]; isLive {
			continue
		}
		s := applySessionFile(byID[sid], sid, r, false)
		byID[sid] = s
	}
	for sid, r := range running {
		s := applySessionFile(byID[sid], sid, r, true)
		byID[sid] = s
	}

	errs = append(errs, c.mergeTranscripts(byID)...)

	out := make([]Session, 0, len(byID))
	for _, s := range byID {
		out = append(out, s)
	}
	return out, errs
}

func applySessionFile(s Session, sid string, r claudeSessionFile, isLive bool) Session {
	s.Agent = AgentClaude
	s.SessionID = sid
	s.Surface = claudeSurface(r.Entrypoint)
	if r.CWD != "" {
		s.WorkingDir = r.CWD
	}
	if r.Version != "" {
		s.Version = r.Version
	}
	if r.StartedAt > 0 {
		s.StartedAt = earliestTime(s.StartedAt, time.UnixMilli(r.StartedAt))
	}
	if s.LastPromptTime.IsZero() && r.StartedAt > 0 {
		s.LastPromptTime = time.UnixMilli(r.StartedAt)
	}
	if isLive {
		s.PID = r.PID
		s.State = claudeState(r.Status)
		s.EndedAt = time.Time{}
		return s
	}
	s.State = StateEnded
	if r.UpdatedAt > 0 {
		s.EndedAt = latestTime(s.EndedAt, time.UnixMilli(r.UpdatedAt))
	}
	s.EndedAt = latestTime(s.EndedAt, s.LastPromptTime)
	return s
}

func (c *ClaudeCollector) mergeTranscripts(byID map[string]Session) []SourceError {
	var errs []SourceError
	// Enrich from transcripts when missing prompt/surface or when transcript is newer.
	for sid, path := range c.transcriptIndex {
		s, exists := byID[sid]
		info, err := os.Stat(path)
		if err != nil {
			continue
		}
		needTranscript := !exists || s.LastPrompt == "" || s.Surface == SurfaceCLI || info.ModTime().After(s.LastPromptTime)
		if !needTranscript {
			continue
		}
		tr, err := c.readTranscriptSummary(path, info)
		if err != nil {
			errs = append(errs, SourceError{Source: path, Err: err.Error()})
			continue
		}
		if !exists {
			s = Session{
				Agent:     AgentClaude,
				Surface:   SurfaceCLI,
				SessionID: sid,
				State:     StateEnded,
			}
		}
		applyTranscriptSummary(&s, tr)
		byID[sid] = s
	}
	return errs
}

func applyTranscriptSummary(s *Session, tr cachedTranscript) {
	if tr.surface != "" {
		s.Surface = tr.surface
	}
	if s.WorkingDir == "" && tr.workingDir != "" {
		s.WorkingDir = tr.workingDir
	}
	if s.Version == "" && tr.version != "" {
		s.Version = tr.version
	}
	if tr.prompt != "" && (s.LastPrompt == "" || tr.timestamp.After(s.LastPromptTime)) {
		s.LastPrompt = tr.prompt
		if !tr.timestamp.IsZero() {
			s.LastPromptTime = tr.timestamp
		}
	}
	if !tr.timestamp.IsZero() {
		s.StartedAt = earliestTime(s.StartedAt, tr.timestamp)
		if !s.IsRunning() {
			s.EndedAt = latestTime(s.EndedAt, tr.timestamp)
		}
	}
}

func earliestTime(a, b time.Time) time.Time {
	if a.IsZero() {
		return b
	}
	if b.IsZero() || a.Before(b) {
		return a
	}
	return b
}

func latestTime(a, b time.Time) time.Time {
	if a.IsZero() {
		return b
	}
	if b.IsZero() || a.After(b) {
		return a
	}
	return b
}

func (c *ClaudeCollector) readHistory() error {
	return c.history.readAppended(
		func() { clear(c.historyByID) },
		func(line []byte) {
			var h claudeHistoryLine
			if err := json.Unmarshal(line, &h); err != nil || h.SessionID == "" {
				return
			}
			ts := time.UnixMilli(h.Timestamp)
			prev, ok := c.historyByID[h.SessionID]
			started := earliestTime(prev.startedAt, ts)
			if ok && ts.Before(prev.timestamp) {
				prev.startedAt = started
				c.historyByID[h.SessionID] = prev
				return
			}
			prompt := formatClaudePrompt(h.Display, h.PastedContents)
			dir := h.Project
			if dir == "" {
				dir = prev.workingDir
			}
			c.historyByID[h.SessionID] = claudeHistoryEntry{
				prompt:     prompt,
				timestamp:  ts,
				startedAt:  started,
				workingDir: dir,
			}
		},
	)
}

func formatClaudePrompt(display string, pasted map[string]json.RawMessage) string {
	disp := strings.TrimSpace(display)
	if len(pasted) == 0 || !strings.Contains(disp, "[Pasted text") {
		return disp
	}
	for _, raw := range pasted {
		var obj struct {
			Content string `json:"content"`
		}
		if err := json.Unmarshal(raw, &obj); err == nil && obj.Content != "" {
			snippet := truncateRunes(strings.TrimSpace(obj.Content), 120)
			return disp + " " + snippet
		}
	}
	return disp
}

func (c *ClaudeCollector) readSessionFiles() (running, exited map[string]claudeSessionFile, errs []SourceError) {
	sessDir := filepath.Join(c.baseDir, "sessions")
	entries, err := os.ReadDir(sessDir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil, nil
		}
		return nil, nil, []SourceError{{Source: sessDir, Err: err.Error()}}
	}
	running = make(map[string]claudeSessionFile)
	exited = make(map[string]claudeSessionFile)
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".json" {
			continue
		}
		p := filepath.Join(sessDir, e.Name())
		data, err := os.ReadFile(p) //#nosec G304 -- reading local session file
		if err != nil {
			errs = append(errs, SourceError{Source: p, Err: err.Error()})
			continue
		}
		var sf claudeSessionFile
		if err := json.Unmarshal(data, &sf); err != nil {
			errs = append(errs, SourceError{Source: p, Err: err.Error()})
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

func (c *ClaudeCollector) refreshTranscriptIndex() {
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

func (c *ClaudeCollector) readTranscriptSummary(path string, info os.FileInfo) (cachedTranscript, error) {
	if cached, ok := c.transcriptCache[path]; ok {
		if cached.mtime.Equal(info.ModTime()) && cached.size == info.Size() {
			return cached, nil
		}
	}
	var out cachedTranscript
	out.mtime = info.ModTime()
	out.size = info.Size()

	err := tailJSONLReverse(path, func(line []byte) bool {
		var tl claudeTranscriptLine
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
		text := extractClaudeUserText(tl.Message)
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

func extractClaudeUserText(raw json.RawMessage) string {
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

func claudeSurface(entrypoint string) string {
	if entrypoint == "claude-vscode" {
		return SurfaceVSCode
	}
	return SurfaceCLI
}

func claudeState(status string) string {
	switch status {
	case StateBusy:
		return StateBusy
	default:
		return StateIdle
	}
}
