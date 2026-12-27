// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

// Package agentperms provides a common permissions IR, YAML loader, settings
// document helpers, and an Agent interface implemented by per-agent packages.
package agentperms

import (
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
)

// ScopeTargets holds the resolved config and optional state file paths for an agent.
type ScopeTargets struct {
	GlobalPath string
	LocalPath  string
	StatePath  string // optional extra state file
}

// ApplyOptions controls Merge and Replace operations.
type ApplyOptions struct {
	GlobalOnly     bool
	LocalOnly      bool
	DryRun         bool
	Backup         bool
	ClearAsk       bool
	ConflictPolicy ConflictPolicy
	Stdout         io.Writer
	WarnOut        io.Writer
}

// Agent defines the common interface implemented by every agent permissions backend.
type Agent interface {
	// Name returns the CLI/config identifier for the agent.
	Name() string

	// ResolvePaths returns the default global, local, and optional state paths.
	ResolvePaths() (ScopeTargets, error)

	// Translate converts the shared IR into agent-specific permissions,
	// trusted workspaces, and sandbox settings.
	Translate(ir *IR, policy UnsupportedPolicy, warnOut io.Writer) (*AgentPermissions, error)

	// Merge merges generated permissions into the target scope(s).
	Merge(targets ScopeTargets, generated *AgentPermissions, opts ApplyOptions) error

	// Replace replaces managed permissions in the target scope(s).
	Replace(targets ScopeTargets, generated *AgentPermissions, opts ApplyOptions) error

	// LoadScope loads a settings file (and optional statePath for global scope)
	// for display and drift analysis.
	LoadScope(path, statePath string) (*ShowScopeEntry, error)

	// Analyze compares installed global and local scopes against generated rules.
	Analyze(global, local *ShowScopeEntry, generated *AgentPermissions) *AnalyzeResult

	// FormatGeneratedText writes translated permissions in human-readable form.
	FormatGeneratedText(w io.Writer, generated *AgentPermissions) error

	// FormatGeneratedJSON writes translated permissions as indented JSON.
	FormatGeneratedJSON(w io.Writer, generated *AgentPermissions) error
}

var (
	registryMu sync.RWMutex
	registry   = map[string]Agent{}
)

// Register registers an Agent implementation by its Name().
func Register(a Agent) {
	registryMu.Lock()
	defer registryMu.Unlock()
	registry[a.Name()] = a
}

// Lookup returns a registered Agent by name.
func Lookup(name string) (Agent, error) {
	registryMu.RLock()
	defer registryMu.RUnlock()
	a, ok := registry[name]
	if !ok {
		return nil, fmt.Errorf("unknown agent %q", name)
	}
	return a, nil
}

// Names returns the sorted names of all registered agents.
func Names() []string {
	registryMu.RLock()
	defer registryMu.RUnlock()
	return slices.Sorted(maps.Keys(registry))
}

// FindRepoRelative searches the current working directory and its ancestors (up
// to and including a .git root) for rel, returning rel as-is if not found.
func FindRepoRelative(rel string) string {
	cwd, err := os.Getwd()
	if err != nil {
		return rel
	}
	dir := cwd
	for {
		candidate := filepath.Join(dir, rel)
		if _, err := os.Stat(candidate); err == nil {
			return candidate
		}
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return rel
}
