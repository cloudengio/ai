// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

// Package agentperms provides a common permissions IR, YAML loader, settings
// document helpers, and an Agent interface implemented by per-agent packages.
package agentperms

import (
	"io"
	"os"
	"path/filepath"
)

// ScopeTargets holds the resolved config and optional state file paths for an agent.
type ScopeTargets struct {
	GlobalPath string
	LocalPath  string
	StatePath  string // optional extra state file
}

// ApplyOptions controls Merge and Replace operations. The zero value is safe
// to use: an empty ConflictPolicy means ConflictDenyWins, and nil writers
// mean that dry-run output goes to os.Stdout and warnings are discarded.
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

	// FormatGeneratedJSON writes translated permissions as indented JSON.
	FormatGeneratedJSON(w io.Writer, generated *AgentPermissions) error
}

// FindRepoRelative returns the path of rel in the current working directory
// or the nearest of its ancestors that contains it, stopping at the root of
// the enclosing git repository (a directory containing .git). If rel is not
// found, it returns rel joined to the repository root, or rel itself if the
// working directory is not within a git repository.
func FindRepoRelative(rel string) string {
	cwd, err := os.Getwd()
	if err != nil {
		return rel
	}
	return findRepoRelative(cwd, rel)
}

func findRepoRelative(dir, rel string) string {
	for {
		candidate := filepath.Join(dir, rel)
		if _, err := os.Stat(candidate); err == nil {
			return candidate
		}
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			return candidate
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return rel
		}
		dir = parent
	}
}
