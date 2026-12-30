// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

// Package claude implements agentsessions.Collector for Claude Code.
package claude

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"time"

	"cloudeng.io/ai/agents/agentsessions"
	"cloudeng.io/ai/agents/agentsessions/localfs"
	"cloudeng.io/ai/agents/internal/sessionimpl"
	"cloudeng.io/cmdutil/registry"
)

// AgentName is the identifier returned by Collector.Name.
const AgentName = "claude"

// Surfaces supported by Claude Code.
const (
	SurfaceCLI    agentsessions.Surface = "cli"
	SurfaceVSCode agentsessions.Surface = "vscode"
)

// DefaultDataDirs returns the commonly used Claude Code data directories.
func DefaultDataDirs() ([]string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("cannot determine home directory: %w", err)
	}
	return []string{filepath.Join(home, ".claude")}, nil
}

// Session represents a Claude Code session.
type Session struct {
	ID         string
	PID        int
	StateVal   string
	Surface    agentsessions.Surface
	WorkingDir string
	LastPrompt string
	PromptTime time.Time
	StartedAt  time.Time
	EndedAt    time.Time
	Version    string
	// Transcript is the path of the session's transcript, if known.
	Transcript string
}

func (s Session) Agent() (name, id, version string, surface agentsessions.Surface, pid int) {
	return AgentName, s.ID, s.Version, s.Surface, s.PID
}

func (s Session) State() (state string, running bool, started, ended time.Time) {
	running = s.StateVal == agentsessions.StateBusy || s.StateVal == agentsessions.StateIdle
	return s.StateVal, running, s.StartedAt, s.EndedAt
}

func (s Session) Prompt() (text, dir string, at time.Time) {
	return s.LastPrompt, s.WorkingDir, s.PromptTime
}

// Contents returns the contents of the session's transcript, if it is
// known, and agentsessions.NoContents otherwise.
// ContentsID implements agentsessions.ContentsIdentifier: it returns the
// path of the session's transcript, or "" if there is none.
func (s Session) ContentsID() string { return s.Transcript }

func (s Session) Contents() agentsessions.Contents {
	if s.Transcript == "" {
		return agentsessions.NoContents{}
	}
	return localfs.NewFileContents([]string{s.Transcript}, DecodeTranscriptLine)
}

// MarshalJSON encodes the Claude Code session as JSON.
func (s Session) MarshalJSON() ([]byte, error) {
	return sessionimpl.MarshalSessionJSON(s)
}

// Collector reads Claude Code session, history, and transcript files. It
// discovers sessions, and watches the files for changes, only while it has
// subscribers.
type Collector struct {
	monitor *localfs.Monitor

	// The following are accessed only by discover, which the monitor
	// never runs concurrently.
	baseDir         string
	history         *localfs.IncrementalJSONL[historyLine]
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

// New creates a Collector rooted at baseDir (defaulting to DefaultDataDirs()),
// configured with opts.
func New(baseDir string, opts ...localfs.Option) (*Collector, error) {
	if baseDir == "" {
		dirs, err := DefaultDataDirs()
		if err != nil {
			return nil, err
		}
		baseDir = dirs[0]
	}
	c := &Collector{
		baseDir:         baseDir,
		history:         localfs.NewIncrementalJSONL[historyLine](filepath.Join(baseDir, "history.jsonl")),
		historyByID:     make(map[string]historyEntry),
		transcriptIndex: make(map[string]string),
		transcriptCache: make(map[string]cachedTranscript),
		isAliveFn:       localfs.IsProcessAlive,
	}
	c.monitor = localfs.NewMonitor(c.discover, c.watchPaths, opts...)
	return c, nil
}

// NewCollector is a cmdutil/registry factory for agentsessions.Register.
// It creates a Collector rooted at the first string argument, if any, or
// at the default data directory.
func NewCollector(_ context.Context, args ...any) (agentsessions.Collector, error) {
	var baseDir string
	if dirs := registry.ConvertAnyArgs[string](args...); len(dirs) > 0 {
		baseDir = dirs[0]
	}
	c, err := New(baseDir)
	if err != nil {
		return nil, err
	}
	return c, nil
}

// Name returns AgentName ("claude").
func (c *Collector) Name() string { return AgentName }

// Surfaces returns the surfaces supported by Claude Code.
func (c *Collector) Surfaces() []agentsessions.Surface {
	return []agentsessions.Surface{SurfaceCLI, SurfaceVSCode}
}

// Subscribe implements agentsessions.Collector.
func (c *Collector) Subscribe(ctx context.Context, f agentsessions.Filter) (agentsessions.Subscription, error) {
	if agentsessions.Excludes(c, f) {
		return agentsessions.NoSessions(ctx), nil
	}
	return c.monitor.Subscribe(ctx, f)
}

// Close implements agentsessions.Collector.
func (c *Collector) Close() error {
	return c.monitor.Close()
}

// watchPaths returns the Claude state directories and files to watch.
func (c *Collector) watchPaths() []string {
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

// discover scans Claude state files and returns all sessions and any
// per-source errors.
func (c *Collector) discover(ctx context.Context) ([]agentsessions.Session, []agentsessions.SourceError) {
	var errs []agentsessions.SourceError
	if err := c.readHistory(ctx); err != nil {
		errs = append(errs, agentsessions.SourceError{Source: c.history.Path(), Err: err.Error()})
	}
	c.refreshTranscriptIndex()

	running, exited, runErrs := c.readSessionFiles()
	errs = append(errs, runErrs...)

	byID := make(map[string]Session, len(c.historyByID))
	for sid, h := range c.historyByID {
		byID[sid] = Session{
			ID:         sid,
			Surface:    SurfaceCLI,
			StateVal:   agentsessions.StateEnded,
			WorkingDir: h.workingDir,
			LastPrompt: h.prompt,
			PromptTime: h.timestamp,
			StartedAt:  h.startedAt,
			EndedAt:    h.timestamp,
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

	errs = append(errs, c.mergeTranscripts(ctx, byID)...)

	out := make([]agentsessions.Session, 0, len(byID))
	for sid, s := range byID {
		s.Transcript = c.transcriptIndex[sid]
		out = append(out, s)
	}
	return out, errs
}

func applySessionFile(s Session, sid string, r sessionFile, isLive bool) Session {
	s.ID = sid
	s.Surface = claudeSurface(r.Entrypoint)
	if r.CWD != "" {
		s.WorkingDir = r.CWD
	}
	if r.Version != "" {
		s.Version = r.Version
	}
	if r.StartedAt > 0 {
		s.StartedAt = agentsessions.EarliestTime(s.StartedAt, time.UnixMilli(r.StartedAt))
	}
	if s.PromptTime.IsZero() && r.StartedAt > 0 {
		s.PromptTime = time.UnixMilli(r.StartedAt)
	}
	if isLive {
		s.PID = r.PID
		s.StateVal = claudeState(r.Status)
		s.EndedAt = time.Time{}
		return s
	}
	s.StateVal = agentsessions.StateEnded
	if r.UpdatedAt > 0 {
		s.EndedAt = agentsessions.LatestTime(s.EndedAt, time.UnixMilli(r.UpdatedAt))
	}
	s.EndedAt = agentsessions.LatestTime(s.EndedAt, s.PromptTime)
	return s
}

func (c *Collector) mergeTranscripts(ctx context.Context, byID map[string]Session) []agentsessions.SourceError {
	var errs []agentsessions.SourceError
	// Enrich from transcripts when missing prompt/surface or when transcript is newer.
	for sid, path := range c.transcriptIndex {
		s, exists := byID[sid]
		info, err := os.Stat(path)
		if err != nil {
			continue
		}
		needTranscript := !exists || s.LastPrompt == "" || s.Surface == SurfaceCLI || info.ModTime().After(s.PromptTime)
		if !needTranscript {
			continue
		}
		tr, err := c.readTranscriptSummary(ctx, path, info)
		if err != nil {
			errs = append(errs, agentsessions.SourceError{Source: path, Err: err.Error()})
			continue
		}
		if !exists {
			s = Session{
				ID:       sid,
				Surface:  SurfaceCLI,
				StateVal: agentsessions.StateEnded,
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
	if tr.prompt != "" && (s.LastPrompt == "" || tr.timestamp.After(s.PromptTime)) {
		s.LastPrompt = tr.prompt
		if !tr.timestamp.IsZero() {
			s.PromptTime = tr.timestamp
		}
	}
	if !tr.timestamp.IsZero() {
		s.StartedAt = agentsessions.EarliestTime(s.StartedAt, tr.timestamp)
		_, running, _, _ := s.State()
		if !running {
			s.EndedAt = agentsessions.LatestTime(s.EndedAt, tr.timestamp)
		}
	}
}

// readHistory reads the prompts appended to history.jsonl since it was last
// read.
func (c *Collector) readHistory(ctx context.Context) error {
	return c.history.ReadAppended(ctx,
		func() { clear(c.historyByID) },
		func(h historyLine) {
			if h.SessionID == "" {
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
	defer c.pruneTranscriptCache()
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

// pruneTranscriptCache drops cached summaries for transcripts that are no
// longer present in the index.
func (c *Collector) pruneTranscriptCache() {
	live := make(map[string]struct{}, len(c.transcriptIndex))
	for _, p := range c.transcriptIndex {
		live[p] = struct{}{}
	}
	maps.DeleteFunc(c.transcriptCache, func(p string, _ cachedTranscript) bool {
		_, ok := live[p]
		return !ok
	})
}

func (c *Collector) readTranscriptSummary(ctx context.Context, path string, info os.FileInfo) (cachedTranscript, error) {
	if cached, ok := c.transcriptCache[path]; ok {
		if cached.mtime.Equal(info.ModTime()) && cached.size == info.Size() {
			return cached, nil
		}
	}
	var out cachedTranscript
	out.mtime = info.ModTime()
	out.size = info.Size()

	err := localfs.LatestJSONL(ctx, path, func(tl transcriptLine) bool {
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
		return SurfaceVSCode
	}
	return SurfaceCLI
}

func claudeState(status string) string {
	switch status {
	case agentsessions.StateBusy:
		return agentsessions.StateBusy
	default:
		return agentsessions.StateIdle
	}
}
