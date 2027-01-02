// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

// Package gographer implements configuration, manifest generation, workspace
// builds, periodic watching, and MCP launching for gograph.
package gographer

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"cloudeng.io/cmdutil/cmdconfig"
)

// DefaultManifestName is the manifest filename expected by gograph at the
// workspace root.
const DefaultManifestName = ".gograph-workspace.yml"

// ConfigSpec returns the cmdconfig.Spec used to locate config.yaml in the
// current directory, ~/Library/Application Support/gographer on macOS, or
// ~/.config/gographer.
func ConfigSpec() cmdconfig.Spec {
	return cmdconfig.Spec{
		Path:      cmdconfig.SearchPathFor("gographer", "gographer"),
		FirstOnly: []cmdconfig.FileType{cmdconfig.FileTypeYAML},
	}
}

// ScopeConfig defines a named workspace scope as a set of groups and/or
// explicit repository paths.
type ScopeConfig struct {
	Groups []string `yaml:"groups,omitempty" doc:"repository group names to include in this scope"`
	Repos  []string `yaml:"repos,omitempty" doc:"explicit repository paths (relative to workspace_root) to include in this scope"`
}

// BuildConfig configures gograph build and periodic watch execution.
type BuildConfig struct {
	Concurrency      int           `yaml:"concurrency,omitempty" doc:"maximum number of parallel gograph builds (defaults to GOMAXPROCS)"`
	Timeout          time.Duration `yaml:"timeout,omitempty" doc:"per-member build timeout (0 disables)"`
	CleanStaleGoWork bool          `yaml:"clean_stale_gowork,omitempty" doc:"remove stale go.work.gograph files before building"`
	Interval         time.Duration `yaml:"interval,omitempty" doc:"default rescan/rebuild interval for watch mode (defaults to 15m)"`
}

// Config configures gographer manifest generation, workspace builds, and watch mode.
type Config struct {
	WorkspaceRoot  string                 `yaml:"workspace_root" doc:"root directory containing all workspace repositories and .gograph-workspace.yml"`
	ManifestName   string                 `yaml:"manifest_name,omitempty" doc:"manifest filename at workspace_root (defaults to .gograph-workspace.yml)"`
	MasterManifest string                 `yaml:"master_manifest,omitempty" doc:"optional secondary path to also write the generated manifest"`
	WorkspaceName  string                 `yaml:"workspace_name,omitempty" doc:"workspace name recorded in the manifest"`
	DefaultScope   string                 `yaml:"default_scope,omitempty" doc:"default scope name in the manifest (defaults to all)"`
	GographBin     string                 `yaml:"gograph_bin,omitempty" doc:"path or name of the gograph binary (defaults to gograph)"`
	Groups         map[string][]string    `yaml:"groups,omitempty" doc:"named lists of repository paths relative to workspace_root"`
	Scopes         map[string]ScopeConfig `yaml:"scopes,omitempty" doc:"named workspace scopes referencing groups and/or repos"`
	ASTOnly        []string               `yaml:"ast_only,omitempty" doc:"member paths (relative to workspace_root) that must use ast precision"`
	Skip           []string               `yaml:"skip,omitempty" doc:"member paths (relative to workspace_root) excluded from the manifest"`
	ExcludeDirs    map[string][]string    `yaml:"exclude_dirs,omitempty" doc:"per-member directories to pass to --exclude-dirs"`
	Build          BuildConfig            `yaml:"build,omitempty" doc:"build and watch execution options"`
}

// Resolved returns a copy of c with ~ expanded and defaults applied.
func (c Config) Resolved(rootOverride string) (Config, error) {
	if rootOverride != "" {
		c.WorkspaceRoot = rootOverride
	}
	c.WorkspaceRoot = expandHome(c.WorkspaceRoot)
	if c.WorkspaceRoot == "" {
		return Config{}, fmt.Errorf("workspace_root is not configured")
	}
	absRoot, err := filepath.Abs(c.WorkspaceRoot)
	if err != nil {
		return Config{}, fmt.Errorf("invalid workspace_root %q: %w", c.WorkspaceRoot, err)
	}
	c.WorkspaceRoot = absRoot
	if c.ManifestName == "" {
		c.ManifestName = DefaultManifestName
	}
	if c.MasterManifest != "" {
		c.MasterManifest = expandHome(c.MasterManifest)
	}
	if c.WorkspaceName == "" {
		c.WorkspaceName = filepath.Base(c.WorkspaceRoot)
	}
	if c.DefaultScope == "" {
		c.DefaultScope = "all"
	}
	if c.GographBin == "" {
		c.GographBin = "gograph"
	} else {
		c.GographBin = expandHome(c.GographBin)
	}
	if c.Build.Concurrency <= 0 {
		c.Build.Concurrency = runtime.GOMAXPROCS(0)
	}
	if c.Build.Interval <= 0 {
		c.Build.Interval = 15 * time.Minute
	}
	return c, nil
}

// ManifestPath returns the full path to the workspace manifest file.
func (c Config) ManifestPath() string {
	return filepath.Join(c.WorkspaceRoot, c.ManifestName)
}

func expandHome(p string) string {
	if p == "~" {
		if home, err := os.UserHomeDir(); err == nil {
			return home
		}
		return p
	}
	if rest, ok := strings.CutPrefix(p, "~/"); ok {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, rest)
		}
	}
	return p
}
