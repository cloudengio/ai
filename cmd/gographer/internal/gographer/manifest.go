// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package gographer

import (
	"bytes"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// ManifestSchemaVersion is the schema_version written to .gograph-workspace.yml.
const ManifestSchemaVersion = "gograph.workspace-manifest.v1"

// Manifest represents a .gograph-workspace.yml file.
type Manifest struct {
	SchemaVersion string          `yaml:"schema_version"`
	Name          string          `yaml:"name"`
	DefaultScope  string          `yaml:"default_scope"`
	Repositories  []ManifestRepo  `yaml:"repositories"`
	Scopes        []ManifestScope `yaml:"scopes,omitempty"`
}

// ManifestRepo describes a single Go module member in a gograph workspace.
type ManifestRepo struct {
	ID          string   `yaml:"id"`
	Path        string   `yaml:"path"`
	Precision   string   `yaml:"precision"`
	ExcludeDirs []string `yaml:"exclude_dirs,omitempty"`
}

// ManifestScope groups member IDs under a named scope.
type ManifestScope struct {
	ID           string   `yaml:"id"`
	Repositories []string `yaml:"repositories"`
}

// GenerateManifest discovers Go modules across cfg.Groups and builds a Manifest.
func GenerateManifest(cfg Config) (*Manifest, error) {
	if len(cfg.Groups) == 0 {
		return nil, fmt.Errorf("no repository groups configured")
	}

	astSet := toSet(cfg.ASTOnly)
	skipSet := toSet(cfg.Skip)

	repoModules, allRepos, err := discoverGroupModules(cfg, astSet, skipSet)
	if err != nil {
		return nil, err
	}
	scopes, err := buildScopes(cfg, repoModules, astSet, skipSet)
	if err != nil {
		return nil, err
	}

	return &Manifest{
		SchemaVersion: ManifestSchemaVersion,
		Name:          cfg.WorkspaceName,
		DefaultScope:  cfg.DefaultScope,
		Repositories:  allRepos,
		Scopes:        scopes,
	}, nil
}

func discoverGroupModules(cfg Config, astSet, skipSet map[string]bool) (map[string][]ManifestRepo, []ManifestRepo, error) {
	groupNames := slices.Sorted(maps.Keys(cfg.Groups))
	repoModules := make(map[string][]ManifestRepo)
	var allRepos []ManifestRepo

	for _, gname := range groupNames {
		for _, repo := range cfg.Groups[gname] {
			if _, seen := repoModules[repo]; seen {
				continue
			}
			mods, err := discoverRepoModules(cfg.WorkspaceRoot, repo, astSet, skipSet, cfg.ExcludeDirs)
			if err != nil {
				return nil, nil, err
			}
			repoModules[repo] = mods
			allRepos = append(allRepos, mods...)
		}
	}
	return repoModules, allRepos, nil
}

func buildScopes(cfg Config, repoModules map[string][]ManifestRepo, astSet, skipSet map[string]bool) ([]ManifestScope, error) {
	scopeNames := slices.Sorted(maps.Keys(cfg.Scopes))
	scopes := make([]ManifestScope, 0, len(scopeNames))
	for _, sname := range scopeNames {
		ms, err := buildScope(cfg, sname, cfg.Scopes[sname], repoModules, astSet, skipSet)
		if err != nil {
			return nil, err
		}
		scopes = append(scopes, ms)
	}
	return scopes, nil
}

func buildScope(cfg Config, sname string, sc ScopeConfig, repoModules map[string][]ManifestRepo, astSet, skipSet map[string]bool) (ManifestScope, error) {
	var repos []string
	for _, g := range sc.Groups {
		groupRepos, ok := cfg.Groups[g]
		if !ok {
			return ManifestScope{}, fmt.Errorf("scope %q references unknown group %q", sname, g)
		}
		repos = append(repos, groupRepos...)
	}
	repos = append(repos, sc.Repos...)

	var ids []string
	seenID := make(map[string]bool)
	for _, repo := range repos {
		mods, ok := repoModules[repo]
		if !ok {
			var err error
			mods, err = discoverRepoModules(cfg.WorkspaceRoot, repo, astSet, skipSet, cfg.ExcludeDirs)
			if err != nil {
				return ManifestScope{}, err
			}
			repoModules[repo] = mods
		}
		for _, m := range mods {
			if !seenID[m.ID] {
				seenID[m.ID] = true
				ids = append(ids, m.ID)
			}
		}
	}
	return ManifestScope{
		ID:           sname,
		Repositories: ids,
	}, nil
}

func discoverRepoModules(root, repo string, astSet, skipSet map[string]bool, excludeDirs map[string][]string) ([]ManifestRepo, error) {
	repoRoot := filepath.Join(root, filepath.FromSlash(repo))
	info, err := os.Stat(repoRoot)
	if err != nil {
		return nil, fmt.Errorf("repository %s: %w", repo, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("repository %s: not a directory", repo)
	}

	modDirs, err := findModuleDirs(repoRoot)
	if err != nil {
		return nil, fmt.Errorf("scanning %s: %w", repo, err)
	}

	out := make([]ManifestRepo, 0, len(modDirs))
	for _, dir := range modDirs {
		memberPath := repo
		if dir != "." {
			memberPath = repo + "/" + dir
		}
		if skipSet[memberPath] {
			continue
		}
		precision := "precise"
		if astSet[memberPath] {
			precision = "ast"
		}
		out = append(out, ManifestRepo{
			ID:          memberID(repo, dir),
			Path:        memberPath,
			Precision:   precision,
			ExcludeDirs: slices.Clone(excludeDirs[memberPath]),
		})
	}
	return out, nil
}

func findModuleDirs(repoRoot string) ([]string, error) {
	var modDirs []string
	err := filepath.WalkDir(repoRoot, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if shouldSkipWalkDir(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Name() != "go.mod" {
			return nil
		}
		rel, err := filepath.Rel(repoRoot, filepath.Dir(path))
		if err != nil {
			return err
		}
		modDirs = append(modDirs, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		return nil, err
	}
	slices.Sort(modDirs)
	return modDirs, nil
}

func shouldSkipWalkDir(name string) bool {
	return name != "." && (strings.HasPrefix(name, ".") || name == "testdata" || name == "vendor")
}

func memberID(repo, dir string) string {
	id := filepath.Base(filepath.FromSlash(repo))
	if strings.HasPrefix(repo, "onyourbehalf/") {
		id = "oyb-" + id
	}
	if dir != "." {
		id += "-" + strings.ReplaceAll(dir, "/", "-")
	}
	return id
}

func toSet(items []string) map[string]bool {
	m := make(map[string]bool, len(items))
	for _, s := range items {
		m[s] = true
	}
	return m
}

// MarshalManifest encodes m as YAML with a generated-file header comment.
func MarshalManifest(m *Manifest) ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteString("# GENERATED by gographer; rerun `gographer manifest generate` rather than editing.\n")
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(m); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// GenerateAndWriteManifest discovers Go modules from cfg, marshals the
// manifest YAML, and—when write is true—writes it atomically to
// cfg.ManifestPath() (and cfg.MasterManifest if configured).
func GenerateAndWriteManifest(cfg Config, write bool) (*Manifest, []byte, error) {
	m, err := GenerateManifest(cfg)
	if err != nil {
		return nil, nil, err
	}
	data, err := MarshalManifest(m)
	if err != nil {
		return nil, nil, err
	}
	if !write {
		return m, data, nil
	}
	if cfg.MasterManifest != "" {
		if err := WriteManifestAtomic(cfg.MasterManifest, data); err != nil {
			return nil, nil, err
		}
	}
	if err := WriteManifestAtomic(cfg.ManifestPath(), data); err != nil {
		return nil, nil, err
	}
	return m, data, nil
}

// LoadManifest reads and parses a .gograph-workspace.yml file.
func LoadManifest(path string) (*Manifest, error) {
	data, err := os.ReadFile(path) //#nosec G304 -- user-configured manifest path
	if err != nil {
		return nil, err
	}
	var m Manifest
	if err := yaml.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", path, err)
	}
	return &m, nil
}

// WriteManifestAtomic writes data to path atomically as a regular file.
func WriteManifestAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".gograph-workspace-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Chmod(0o644); err != nil { //#nosec G302 -- workspace manifest is non-secret
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil { //#nosec G703 -- temp file in target dir
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

// FindWorkspaceRoot walks upward from startDir until it finds manifestName.
func FindWorkspaceRoot(startDir, manifestName string) (string, error) {
	if manifestName == "" {
		manifestName = DefaultManifestName
	}
	dir, err := filepath.Abs(startDir)
	if err != nil {
		return "", err
	}
	for {
		info, err := os.Stat(filepath.Join(dir, manifestName))
		if err == nil && !info.IsDir() {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("no %s found at or above %s", manifestName, startDir)
		}
		dir = parent
	}
}
