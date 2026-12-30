// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

// Package agy implements agentsessions.Collector for Antigravity (agy).
package agy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"cloudeng.io/ai/agents/agentsessions"
	"cloudeng.io/ai/agents/agentsessions/localfs"
	"cloudeng.io/ai/agents/internal/sessionimpl"
	"cloudeng.io/cmdutil/registry"
)

// AgentName is the identifier returned by Collector.Name.
const AgentName = "agy"

// Surfaces supported by Antigravity.
const (
	SurfaceCLI    agentsessions.Surface = "cli"
	SurfaceVSCode agentsessions.Surface = "vscode"
	SurfaceApp    agentsessions.Surface = "app"
)

// DefaultDataDirs returns the commonly used Antigravity data directories
// under ~/.gemini.
func DefaultDataDirs() ([]string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("cannot determine home directory: %w", err)
	}
	return []string{
		filepath.Join(home, ".gemini", "antigravity-cli"),
		filepath.Join(home, ".gemini", "antigravity"),
	}, nil
}

// Session represents an Antigravity (agy) session.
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
	// Transcript is the path of the session's transcript, if it has one.
	// Daemon hub sessions do not.
	Transcript string
}

func (s Session) Agent() (name, id, version string, surface agentsessions.Surface, pid int) {
	return AgentName, s.ID, s.Version, s.Surface, s.PID
}

func (s Session) State() (state string, running bool, started, ended time.Time) {
	return s.StateVal, s.StateVal == agentsessions.StateActive, s.StartedAt, s.EndedAt
}

func (s Session) Prompt() (text, dir string, at time.Time) {
	return s.LastPrompt, s.WorkingDir, s.PromptTime
}

// Contents returns the contents of the session's transcript, if it has
// one, and agentsessions.NoContents otherwise.
// ContentsID implements agentsessions.ContentsIdentifier: it returns the
// path of the session's transcript, or "" if there is none.
func (s Session) ContentsID() string { return s.Transcript }

func (s Session) Contents() agentsessions.Contents {
	if s.Transcript == "" {
		return agentsessions.NoContents{}
	}
	return localfs.NewFileContents([]string{s.Transcript}, DecodeTranscriptLine)
}

// MarshalJSON encodes the Antigravity session as JSON.
func (s Session) MarshalJSON() ([]byte, error) {
	return sessionimpl.MarshalSessionJSON(s)
}

// Collector reads Antigravity (agy) history, presence locks, daemon hubs,
// and transcripts. It discovers sessions, and watches the files for changes,
// only while it has subscribers.
type Collector struct {
	monitor *localfs.Monitor
	// The sources are accessed only by discover, which the monitor never
	// runs concurrently.
	sources   []source
	surfaces  []agentsessions.Surface
	lockFn    func(path string) (bool, error)
	isAliveFn func(pid int, procStart string) bool
	hubInfoFn func(pid int, defaultSurface agentsessions.Surface) (agentsessions.Surface, string)
}

type source struct {
	dataDir     string
	surface     agentsessions.Surface
	history     *localfs.IncrementalJSONL[historyLine]
	historyByID map[string]historyEntry
	hubs        map[string]hubInfo // keyed by hub file path
}

// hubInfo caches what was learnt by inspecting a hub's process, which is
// valid for as long as the hub file names the same pid and is not rewritten.
type hubInfo struct {
	pid     int
	modTime time.Time
	surface agentsessions.Surface
	dir     string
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

// NewCollector is a cmdutil/registry factory for agentsessions.Register.
// It creates a Collector for the data directories given as string arguments,
// or for the default data directories if there are none.
func NewCollector(_ context.Context, args ...any) (agentsessions.Collector, error) {
	c, err := New(registry.ConvertAnyArgs[string](args...)...)
	if err != nil {
		return nil, err
	}
	return c, nil
}

// New creates a Collector for the given data directories (defaulting to
// DefaultDataDirs()).
func New(dataDirs ...string) (*Collector, error) {
	return NewWithOptions(dataDirs, nil)
}

// NewWithOptions is like New, but configures the Collector with opts.
func NewWithOptions(dataDirs []string, opts []localfs.Option) (*Collector, error) {
	if len(dataDirs) == 0 {
		var err error
		dataDirs, err = DefaultDataDirs()
		if err != nil {
			return nil, err
		}
	}
	sources := make([]source, 0, len(dataDirs))
	var surfaces []agentsessions.Surface
	for _, dir := range dataDirs {
		surface := SurfaceCLI
		if filepath.Base(filepath.Clean(dir)) == "antigravity" {
			surface = SurfaceApp
			if !slices.Contains(surfaces, SurfaceVSCode) {
				surfaces = append(surfaces, SurfaceVSCode)
			}
		}
		if !slices.Contains(surfaces, surface) {
			surfaces = append(surfaces, surface)
		}
		sources = append(sources, source{
			dataDir:     dir,
			surface:     surface,
			history:     localfs.NewIncrementalJSONL[historyLine](filepath.Join(dir, "history.jsonl")),
			historyByID: make(map[string]historyEntry),
			hubs:        make(map[string]hubInfo),
		})
	}
	c := &Collector{
		sources:   sources,
		surfaces:  surfaces,
		lockFn:    localfs.IsLockHeld,
		isAliveFn: localfs.IsProcessAlive,
		hubInfoFn: inspectHubProcess,
	}
	c.monitor = localfs.NewMonitor(c.discover, c.watchPaths, opts...)
	return c, nil
}

// Name returns AgentName ("agy").
func (c *Collector) Name() string { return AgentName }

// Surfaces returns the surfaces configured for this collector.
func (c *Collector) Surfaces() []agentsessions.Surface {
	return slices.Clone(c.surfaces)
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

// watchPaths returns the Antigravity data directories and files to watch.
func (c *Collector) watchPaths() []string {
	paths := make([]string, 0, len(c.sources)*4)
	for _, src := range c.sources {
		paths = append(paths,
			src.dataDir,
			filepath.Join(src.dataDir, "history.jsonl"),
			filepath.Join(src.dataDir, "presence"),
			filepath.Join(src.dataDir, "daemon"),
		)
	}
	return paths
}

// discover scans Antigravity state files and returns all sessions and any
// per-source errors.
func (c *Collector) discover(ctx context.Context) ([]agentsessions.Session, []agentsessions.SourceError) {
	var all []agentsessions.Session
	var errs []agentsessions.SourceError
	for i := range c.sources {
		sessions, srcErrs := c.collectSource(ctx, &c.sources[i])
		all = append(all, sessions...)
		errs = append(errs, srcErrs...)
	}
	return all, errs
}

func transcriptPath(dataDir, cid string) string {
	return filepath.Join(dataDir, "brain", cid, ".system_generated", "logs", "transcript.jsonl")
}

func (c *Collector) collectSource(ctx context.Context, src *source) ([]agentsessions.Session, []agentsessions.SourceError) {
	var errs []agentsessions.SourceError
	if err := readHistory(ctx, src); err != nil {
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
			ID:         cid,
			StateVal:   state,
			Surface:    src.surface,
			WorkingDir: h.workspace,
			LastPrompt: h.prompt,
			PromptTime: h.timestamp,
			StartedAt:  h.startedAt,
			EndedAt:    endedAt,
			Transcript: transcriptPath(src.dataDir, cid),
		}
	}

	// Fallback to transcript for active conversations that have no history entry.
	for cid := range activeIDs {
		if _, ok := byID[cid]; ok {
			continue
		}
		transcript := transcriptPath(src.dataDir, cid)
		prompt, ts := readTranscriptFallback(ctx, transcript)
		byID[cid] = Session{
			ID:         cid,
			StateVal:   agentsessions.StateActive,
			Surface:    src.surface,
			LastPrompt: prompt,
			PromptTime: ts,
			StartedAt:  ts,
			Transcript: transcript,
		}
	}

	hubSessions, hubErrs := c.collectHubs(src)
	errs = append(errs, hubErrs...)

	out := make([]agentsessions.Session, 0, len(byID)+len(hubSessions))
	for _, s := range byID {
		out = append(out, s)
	}
	out = append(out, hubSessions...)
	return out, errs
}

type hubFile struct {
	PID           int    `json:"pid"`
	HTTPPort      int    `json:"httpPort"`
	LSVersion     string `json:"lsVersion"`
	SubclientType string `json:"subclientType"`
}

func (c *Collector) collectHubs(src *source) ([]agentsessions.Session, []agentsessions.SourceError) {
	daemonDir := filepath.Join(src.dataDir, "daemon")
	entries, err := os.ReadDir(daemonDir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, []agentsessions.SourceError{{Source: daemonDir, Err: err.Error()}}
	}
	var out []agentsessions.Session
	var errs []agentsessions.SourceError
	live := make(map[string]bool, len(entries))
	defer maps.DeleteFunc(src.hubs, func(p string, _ hubInfo) bool { return !live[p] })
	for _, e := range entries {
		if e.IsDir() || !strings.HasPrefix(e.Name(), "hub_") || filepath.Ext(e.Name()) != ".json" {
			continue
		}
		p := filepath.Join(daemonDir, e.Name())
		data, err := os.ReadFile(p) //#nosec G304 -- reading local daemon hub file
		if err != nil {
			errs = append(errs, agentsessions.SourceError{Source: p, Err: err.Error()})
			continue
		}
		var hf hubFile
		if err := json.Unmarshal(data, &hf); err != nil {
			errs = append(errs, agentsessions.SourceError{Source: p, Err: err.Error()})
			continue
		}
		if !c.isAliveFn(hf.PID, "") {
			continue
		}
		var started time.Time
		if info, err := e.Info(); err == nil {
			started = info.ModTime()
		}
		live[p] = true
		surface, dir := c.inspectHub(src, p, hf.PID, started)
		id := strings.TrimSuffix(e.Name(), ".json")
		if hf.HTTPPort > 0 {
			id = fmt.Sprintf("hub-%d", hf.HTTPPort)
		}
		s := Session{
			ID:         id,
			PID:        hf.PID,
			StateVal:   agentsessions.StateActive,
			Surface:    surface,
			WorkingDir: dir,
			PromptTime: started,
			StartedAt:  started,
			Version:    hf.LSVersion,
		}
		out = append(out, s)
	}
	return out, errs
}

// inspectHub returns the surface and working directory of the hub described
// by the hub file p, inspecting its process only if the file is new, has
// been rewritten, or names a different process since it was last inspected.
func (c *Collector) inspectHub(src *source, p string, pid int, modTime time.Time) (agentsessions.Surface, string) {
	if h, ok := src.hubs[p]; ok && h.pid == pid && h.modTime.Equal(modTime) {
		return h.surface, h.dir
	}
	surface, dir := c.hubInfoFn(pid, src.surface)
	src.hubs[p] = hubInfo{pid: pid, modTime: modTime, surface: surface, dir: dir}
	return surface, dir
}

// parseHubArgs parses the output of "ps -o ppid=,args=", returning the
// parent pid and the value of the process's --add-dir= flag, if any. The
// value extends to the next " --" flag, or to the end of the arguments, so
// that it may contain spaces; ps does not quote arguments, so a directory
// whose name contains " --" is truncated.
func parseHubArgs(out string) (ppid int, dir string) {
	ppidStr, args, _ := strings.Cut(strings.TrimSpace(out), " ")
	ppid, err := strconv.Atoi(ppidStr)
	if err != nil {
		ppid = 0
	}
	const flag = "--add-dir="
	if i := strings.Index(" "+args, " "+flag); i >= 0 {
		v := args[i+len(flag):]
		if end := strings.Index(v, " --"); end >= 0 {
			v = v[:end]
		}
		dir = strings.TrimSpace(v)
	}
	return ppid, dir
}

func inspectHubProcess(pid int, defaultSurface agentsessions.Surface) (agentsessions.Surface, string) {
	if pid <= 0 {
		return defaultSurface, ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "ps", "-ww", "-p", strconv.Itoa(pid), "-o", "ppid=,args=").Output() //#nosec G204 -- pid is a validated integer
	if err != nil {
		return defaultSurface, ""
	}
	ppid, dir := parseHubArgs(string(out))
	if ppid <= 0 {
		return defaultSurface, dir
	}
	pout, err := exec.CommandContext(ctx, "ps", "-p", strconv.Itoa(ppid), "-o", "comm=").Output() //#nosec G204 -- ppid is a validated integer
	if err == nil {
		comm := string(pout)
		if strings.Contains(comm, "Visual Studio Code") || strings.Contains(comm, "Code Helper") {
			return SurfaceVSCode, dir
		}
	}
	return defaultSurface, dir
}

// readHistory reads the prompts appended to src's history.jsonl since it was
// last read.
func readHistory(ctx context.Context, src *source) error {
	return src.history.ReadAppended(ctx,
		func() { clear(src.historyByID) },
		func(h historyLine) {
			if h.ConversationID == "" {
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

func readTranscriptFallback(ctx context.Context, p string) (string, time.Time) {
	var (
		prompt string
		ts     time.Time
	)
	_ = localfs.LatestJSONL(ctx, p, func(tl transcriptLine) bool {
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
