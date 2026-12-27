// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package agentperms_test

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"cloudeng.io/ai/agents/agentperms"
)

func writeTempYAML(t *testing.T, dir, name, content string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func setupTestSettings(t *testing.T) (string, *agentperms.AgentPermissions) {
	t.Helper()
	dir := t.TempDir()
	target := filepath.Join(dir, "settings.local.json")
	initial := `{
  "enabledMcpjsonServers": ["gograph"],
  "permissions": {
    "defaultMode": "manual",
    "allow": ["cmd(git status)", "cmd(git push *)"],
    "ask": ["cmd(rm -rf *)"],
    "deny": ["read(./.env)"]
  }
}
`
	if err := os.WriteFile(target, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}
	generated := &agentperms.AgentPermissions{
		Allow: []string{"cmd(git status)", "cmd(go test *)"},
		Deny:  []string{"cmd(git push *)", "read(./.env)"},
	}
	return target, generated
}

func TestAnalyze(t *testing.T) {
	target, generated := setupTestSettings(t)
	doc, exists, err := agentperms.LoadSettings(target)
	if err != nil || !exists {
		t.Fatalf("LoadSettings failed: exists=%v err=%v", exists, err)
	}
	allow, ask, deny, err := doc.ExtractPermissions()
	if err != nil {
		t.Fatal(err)
	}
	res := agentperms.AnalyzeScopes(nil, &agentperms.ShowScopeEntry{Exists: true, Allow: allow, Ask: ask, Deny: deny}, generated)
	if res.Equal() {
		t.Fatal("expected drift")
	}
	if !slices.Equal(res.InYAMLOnly.Allow, []string{"cmd(go test *)"}) {
		t.Errorf("unexpected InYAMLOnly.Allow: %v", res.InYAMLOnly.Allow)
	}
	if !slices.Equal(res.InAgentOnly.Allow, []string{"cmd(git push *)"}) {
		t.Errorf("unexpected InAgentOnly.Allow: %v", res.InAgentOnly.Allow)
	}
	if len(res.Conflicts) != 1 {
		t.Errorf("expected 1 conflict, got %v", res.Conflicts)
	}
}

func TestMerge(t *testing.T) {
	target, generated := setupTestSettings(t)
	doc, _, err := agentperms.LoadSettings(target)
	if err != nil {
		t.Fatal(err)
	}
	var warnBuf bytes.Buffer
	if err := agentperms.Merge(doc, generated, agentperms.ConflictDenyWins, &warnBuf); err != nil {
		t.Fatal(err)
	}
	if err := doc.WriteAtomic(target, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(target + ".bak"); err != nil {
		t.Errorf("expected backup file: %v", err)
	}

	mergedDoc, _, err := agentperms.LoadSettings(target)
	if err != nil {
		t.Fatal(err)
	}
	allow, ask, deny, err := mergedDoc.ExtractPermissions()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(allow, []string{"cmd(git status)", "cmd(go test *)"}) {
		t.Errorf("merged allow mismatch: %v", allow)
	}
	if !slices.Equal(ask, []string{"cmd(rm -rf *)"}) {
		t.Errorf("merged ask mismatch: %v", ask)
	}
	if !slices.Equal(deny, []string{"read(./.env)", "cmd(git push *)"}) {
		t.Errorf("merged deny mismatch: %v", deny)
	}

	rawBytes, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rawBytes), `"enabledMcpjsonServers"`) || !strings.Contains(string(rawBytes), `"defaultMode"`) {
		t.Errorf("unrelated JSON keys were not preserved:\n%s", string(rawBytes))
	}
}

func TestReplace(t *testing.T) {
	target, generated := setupTestSettings(t)
	doc, _, err := agentperms.LoadSettings(target)
	if err != nil {
		t.Fatal(err)
	}
	if err := agentperms.Replace(doc, generated, false); err != nil {
		t.Fatal(err)
	}
	_, askAfter, _, err := doc.ExtractPermissions()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(askAfter, []string{"cmd(rm -rf *)"}) {
		t.Errorf("expected ask preserved, got %v", askAfter)
	}

	if err := agentperms.Replace(doc, generated, true); err != nil {
		t.Fatal(err)
	}
	_, askCleared, _, err := doc.ExtractPermissions()
	if err != nil {
		t.Fatal(err)
	}
	if len(askCleared) != 0 {
		t.Errorf("expected ask cleared, got %v", askCleared)
	}
}

func TestShowFormat(t *testing.T) {
	dir := t.TempDir()
	globalPath := filepath.Join(dir, "global.json")
	localPath := filepath.Join(dir, "local.json")

	if err := os.WriteFile(globalPath, []byte(`{"permissions":{"allow":["cmd(git status)"],"deny":["read(./.env)"]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(localPath, []byte(`{"permissions":{"allow":["cmd(go test *)"],"ask":["cmd(git push *)"]}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	g, err := agentperms.LoadShowScope(globalPath, agentperms.SandboxSpec{})
	if err != nil {
		t.Fatal(err)
	}
	l, err := agentperms.LoadShowScope(localPath, agentperms.SandboxSpec{})
	if err != nil {
		t.Fatal(err)
	}
	res := &agentperms.ShowResult{Global: g, Local: l}
	var buf bytes.Buffer
	if err := res.FormatText(&buf); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, want := range []string{
		"[global] cmd(git status)",
		"[local ] cmd(go test *)",
		"[local ] cmd(git push *)",
		"[global] read(./.env)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("expected %q in output:\n%s", want, out)
		}
	}
}

func TestListVars(t *testing.T) {
	dir := t.TempDir()
	f := writeTempYAML(t, dir, "list.yaml", `
allow:
  - name: read-dirs
    match: '^git\s+status$'
    permissions:
      - read_glob(${DIRS})
      - trusted_workspace(${WORKSPACES})
`)
	cfg, err := agentperms.Load(t.Context(), []string{f}, agentperms.LoadOptions{
		ListVars: map[string][]string{
			"DIRS":       {"/a/**", "/b/file.txt"},
			"WORKSPACES": {"/ws/one/**", "/ws/two/"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	ir, err := agentperms.ExtractIR(cfg)
	if err != nil {
		t.Fatal(err)
	}
	out := &agentperms.AgentPermissions{}
	if err := agentperms.TranslateTrustedWorkspaces(ir.Trusted, out); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(out.TrustedWorkspaces, []string{"/ws/one", "/ws/two"}) {
		t.Errorf("unexpected TrustedWorkspaces: %v", out.TrustedWorkspaces)
	}
	if len(ir.Files) != 2 || ir.Files[0].Pattern != "/a/**" || ir.Files[1].Pattern != "/b/file.txt" {
		t.Errorf("unexpected Files: %+v", ir.Files)
	}
}

func TestLoadMergesMultipleFiles(t *testing.T) {
	dir := t.TempDir()
	f1 := writeTempYAML(t, dir, "one.yaml", `
variables:
  root: /repo
deny:
  - match: '^rm\s+-rf\b'
allow:
  - name: rm
    match: '^rm\b'
`)
	f2 := writeTempYAML(t, dir, "two.yaml", `
deny:
  - match: '^git\s+push\b'
allow:
  - name: git
    match: '^git\b'
    permissions:
      - read_glob('${root}/**')
`)
	f3 := writeTempYAML(t, dir, "three.yaml", `
allow:
  - name: ls
    match: '^ls\b'
`)
	cfg, err := agentperms.Load(t.Context(), []string{f1, f2, f3}, agentperms.LoadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	ir, err := agentperms.ExtractIR(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(ir.Commands) != 5 {
		t.Errorf("expected 5 commands across merged files, got %d", len(ir.Commands))
	}
	if len(ir.Files) != 1 || ir.Files[0].Pattern != "/repo/**" {
		t.Errorf("expected /repo/** file rule, got %+v", ir.Files)
	}
}
