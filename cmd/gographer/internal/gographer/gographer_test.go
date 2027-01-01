// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package gographer_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"cloudeng.io/ai/cmd/gographer/internal/gographer"
	"cloudeng.io/cmdutil/cmdrunner"
)

func setupTestWorkspace(t *testing.T) (string, gographer.Config) {
	t.Helper()
	root := t.TempDir()
	for _, rel := range []string{
		"cloudengio/go.pkgs/algo",
		"cloudengio/go.pkgs/cmdutil",
		"cloudengio/go-keychain",
		"cloudengio/glean/gleansdk",
		"onyourbehalf/core",
	} {
		dir := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/"+rel+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// testdata go.mod must be ignored.
	td := filepath.Join(root, "cloudengio", "go.pkgs", "testdata", "sub")
	if err := os.MkdirAll(td, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(td, "go.mod"), []byte("module ignored\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg := gographer.Config{
		WorkspaceRoot: root,
		WorkspaceName: "test-ws",
		DefaultScope:  "all",
		Groups: map[string][]string{
			"cloudengio":   {"cloudengio/go.pkgs", "cloudengio/go-keychain", "cloudengio/glean"},
			"onyourbehalf": {"onyourbehalf/core"},
		},
		Scopes: map[string]gographer.ScopeConfig{
			"cloudengio":   {Groups: []string{"cloudengio"}},
			"onyourbehalf": {Groups: []string{"onyourbehalf"}, Repos: []string{"cloudengio/go.pkgs"}},
			"all":          {Groups: []string{"cloudengio", "onyourbehalf"}},
		},
		ASTOnly:     []string{"cloudengio/go-keychain"},
		Skip:        []string{"cloudengio/glean/gleansdk"},
		ExcludeDirs: map[string][]string{"cloudengio/go-keychain": {"ios"}},
		Build:       gographer.BuildConfig{Concurrency: 2, CleanStaleGoWork: true},
	}
	resolved, err := cfg.Resolved("")
	if err != nil {
		t.Fatal(err)
	}
	return root, resolved
}

func TestGenerateAndLoadManifest(t *testing.T) {
	root, cfg := setupTestWorkspace(t)
	m, data, err := gographer.GenerateAndWriteManifest(cfg, true)
	if err != nil {
		t.Fatal(err)
	}
	if m.SchemaVersion != gographer.ManifestSchemaVersion {
		t.Errorf("unexpected schema version: %q", m.SchemaVersion)
	}
	if len(m.Repositories) != 4 {
		t.Fatalf("expected 4 repositories, got %d: %+v", len(m.Repositories), m.Repositories)
	}

	byID := make(map[string]gographer.ManifestRepo, len(m.Repositories))
	for _, r := range m.Repositories {
		byID[r.ID] = r
	}
	if kc := byID["go-keychain"]; kc.Precision != "ast" || !slices.Equal(kc.ExcludeDirs, []string{"ios"}) {
		t.Errorf("unexpected go-keychain entry: %+v", kc)
	}
	if oyb := byID["oyb-core"]; oyb.Precision != "precise" || oyb.Path != "onyourbehalf/core" {
		t.Errorf("unexpected oyb-core entry: %+v", oyb)
	}

	loaded, err := gographer.LoadManifest(filepath.Join(root, gographer.DefaultManifestName))
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Scopes) != 3 || !bytes.Contains(data, []byte("gograph.workspace-manifest.v1")) {
		t.Errorf("unexpected loaded manifest: %+v", loaded)
	}

	foundRoot, err := gographer.FindWorkspaceRoot(filepath.Join(root, "cloudengio", "go.pkgs", "algo"), "")
	if err != nil || foundRoot != root {
		t.Errorf("FindWorkspaceRoot = (%q, %v), want %q", foundRoot, err, root)
	}
}

func TestBuildWithFakeExecutor(t *testing.T) {
	root, cfg := setupTestWorkspace(t)
	m, _, err := gographer.GenerateAndWriteManifest(cfg, true)
	if err != nil {
		t.Fatal(err)
	}

	stale := filepath.Join(root, "cloudengio", "go.pkgs", "go.work.gograph")
	if err := os.WriteFile(stale, []byte("go 1.27\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var calls []string
	exec := cmdrunner.ExecutorFunc(func(_ context.Context, spec cmdrunner.Spec) (cmdrunner.Result, error) {
		mu.Lock()
		calls = append(calls, spec.Dir+": "+cmdrunner.FormatCommandLine(spec.Name, spec.Args...))
		mu.Unlock()

		if !slices.Contains(spec.Env, "GOWORK=off") {
			return cmdrunner.Result{}, errors.New("missing GOWORK=off")
		}
		if strings.HasSuffix(spec.Dir, "go-keychain") {
			return cmdrunner.Result{Spec: spec, Stderr: []byte("precise enrichment failed\n")}, nil
		}
		return cmdrunner.Result{Spec: spec, Stdout: []byte("ok\n")}, nil
	})

	var stdout, stderr bytes.Buffer
	summary, err := gographer.Build(t.Context(), cfg, m, gographer.BuildOptions{
		Stdout:   &stdout,
		Stderr:   &stderr,
		Executor: exec,
	})
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	if _, err := os.Stat(stale); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("expected stale go.work.gograph removed, err=%v", err)
	}
	if summary.Built != 4 {
		t.Errorf("Built = %d, want 4", summary.Built)
	}
	if !slices.Equal(summary.Fallbacks, []string{"cloudengio/go-keychain"}) {
		t.Errorf("Fallbacks = %v, want [cloudengio/go-keychain]", summary.Fallbacks)
	}
	if len(calls) != 6 { // 4 members + workspace build + workspace status
		t.Errorf("expected 6 command calls, got %d: %v", len(calls), calls)
	}
}
