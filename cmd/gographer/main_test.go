// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCLIManifestAndDryRunBuild(t *testing.T) {
	root := t.TempDir()
	modDir := filepath.Join(root, "cloudengio", "repo1")
	if err := os.MkdirAll(modDir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(modDir, "go.mod"), []byte("module example.com/repo1\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	cfgPath := filepath.Join(t.TempDir(), "config.yaml")
	cfgYAML := "workspace_root: " + root + "\n" +
		"groups:\n  cloudengio:\n    - cloudengio/repo1\n" +
		"scopes:\n  all:\n    groups: [cloudengio]\n"
	if err := os.WriteFile(cfgPath, []byte(cfgYAML), 0o600); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	cli := buildCLI(runnerIO{stdout: &stdout, stderr: &stderr})

	if err := cli.DispatchWithArgs(t.Context(), "gographer", "--config="+cfgPath, "manifest", "generate"); err != nil {
		t.Fatalf("manifest generate failed: %v (stderr: %s)", err, stderr.String())
	}
	if !strings.Contains(stdout.String(), "installed ") || !strings.Contains(stdout.String(), "(1 members)") {
		t.Errorf("unexpected manifest generate output:\n%s", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	if err := cli.DispatchWithArgs(t.Context(), "gographer", "--config="+cfgPath, "build", "--dry-run"); err != nil {
		t.Fatalf("build --dry-run failed: %v (stderr: %s)", err, stderr.String())
	}
	for _, want := range []string{
		"[dry-run]",
		"GOWORK=off",
		"gograph build --precise .",
		"gograph workspace build",
		"gograph workspace status",
	} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("missing %q in dry-run output:\n%s", want, stdout.String())
		}
	}
}
