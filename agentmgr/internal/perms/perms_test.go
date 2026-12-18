// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package perms_test

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"cloudeng.io/ai/agentmgr/internal/perms"
)

func writeTempYAML(t *testing.T, dir, name, content string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLoadAndTranslateClaude(t *testing.T) {
	dir := t.TempDir()
	f1 := writeTempYAML(t, dir, "base.yaml", `
permissions:
  fs-ro:
    - read_glob('${ROOT}/docs/**')
    - '!read_glob("${ROOT}/secrets/**")'
network:
  web:
    domains:
      allow:
        - pkg.go.dev
      deny:
        - evil.example.com
    urls:
      allow_prefixes:
        - https://api.github.com/
`)
	f2 := writeTempYAML(t, dir, "rules.yaml", `
apply_permissions:
  fs-ro: [all]
deny:
  - name: no-push
    match: '^git\s+push\b'
allow:
  - name: git-status
    match: '^git\s+status$'
    permissions:
      - write_glob('${ROOT}/src/**')
      - netacl('web')
  - name: go-test
    match: '^go\s+test(\s+.*)?$'
  - name: ls-la
    match:
      program: ls
      args: ['-la']
  - name: cat-any
    match:
      program: cat
`)

	cfg, err := perms.Load(t.Context(), []string{f1, f2}, perms.LoadOptions{
		Vars: map[string]string{"ROOT": "/workspace"},
	})
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	ir, err := perms.ExtractIR(cfg)
	if err != nil {
		t.Fatalf("ExtractIR failed: %v", err)
	}

	got, err := perms.TranslateClaude(ir, perms.UnsupportedError, nil)
	if err != nil {
		t.Fatalf("TranslateClaude failed: %v", err)
	}

	wantAllow := []string{
		"Bash(cat *)",
		"Bash(git status)",
		"Bash(go test *)",
		"Bash(ls -la)",
		"Edit(//workspace/src/**)",
		"Read(//workspace/docs/**)",
		"WebFetch(domain:pkg.go.dev)",
		"WebFetch(https://api.github.com/*)",
	}
	wantDeny := []string{
		"Bash(git push *)",
		"Read(//workspace/secrets/**)",
		"WebFetch(domain:evil.example.com)",
	}
	if !slices.Equal(got.Allow, wantAllow) {
		t.Errorf("Allow mismatch:\n got: %v\nwant: %v", got.Allow, wantAllow)
	}
	if !slices.Equal(got.Deny, wantDeny) {
		t.Errorf("Deny mismatch:\n got: %v\nwant: %v", got.Deny, wantDeny)
	}
}

func TestTranslateAgy(t *testing.T) {
	dir := t.TempDir()
	f := writeTempYAML(t, dir, "agy.yaml", `
network:
  web:
    domains:
      allow:
        - pkg.go.dev
      deny:
        - evil.example.com
    urls:
      allow_prefixes:
        - https://api.github.com/
deny:
  - name: no-rm
    match: '^rm\s+-rf\s+/'
allow:
  - name: status
    match: '^git\s+status$'
    permissions:
      - read_glob('/workspace/**')
      - write_glob('/workspace/src/**')
      - '!read_glob("/workspace/.env")'
      - netacl('web')
  - name: log
    match: '^git\s+log.*'
`)

	cfg, err := perms.Load(t.Context(), []string{f}, perms.LoadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	ir, err := perms.ExtractIR(cfg)
	if err != nil {
		t.Fatal(err)
	}
	got, err := perms.TranslateAgy(ir, perms.UnsupportedError, nil)
	if err != nil {
		t.Fatal(err)
	}

	wantAllow := []string{
		"command(git status)",
		"command(regex:^git\\s+log.*)",
		"read_file(/workspace/**)",
		"read_url(domain:pkg.go.dev)",
		"read_url(https://api.github.com/*)",
		"write_file(/workspace/src/**)",
	}
	wantDeny := []string{
		"command(regex:^rm\\s+-rf\\s+/)",
		"read_file(/workspace/.env)",
		"read_url(domain:evil.example.com)",
	}
	if !slices.Equal(got.Allow, wantAllow) {
		t.Errorf("Allow mismatch:\n got: %v\nwant: %v", got.Allow, wantAllow)
	}
	if !slices.Equal(got.Deny, wantDeny) {
		t.Errorf("Deny mismatch:\n got: %v\nwant: %v", got.Deny, wantDeny)
	}
}

func TestUnsupportedHandling(t *testing.T) {
	dir := t.TempDir()
	f := writeTempYAML(t, dir, "unsupported.yaml", `
allow:
  - name: complex
    match: '^git\s+(status|diff)$'
    permissions:
      - env_new()
      - signal(none)
      - read_regex('^/tmp/.*$')
`)

	cfg, err := perms.Load(t.Context(), []string{f}, perms.LoadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	ir, err := perms.ExtractIR(cfg)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := perms.TranslateClaude(ir, perms.UnsupportedError, nil); err == nil {
		t.Fatal("expected error in UnsupportedError mode, got nil")
	}

	var warnBuf bytes.Buffer
	got, err := perms.TranslateClaude(ir, perms.UnsupportedWarn, &warnBuf)
	if err != nil {
		t.Fatalf("unexpected error in UnsupportedWarn mode: %v", err)
	}
	if len(got.Allow) != 0 || len(got.Deny) != 0 {
		t.Errorf("expected empty rules, got %+v", got)
	}
	if !strings.Contains(warnBuf.String(), "warning:") {
		t.Errorf("expected warnings, got %q", warnBuf.String())
	}

	warnBuf.Reset()
	if _, err := perms.TranslateClaude(ir, perms.UnsupportedIgnore, &warnBuf); err != nil {
		t.Fatalf("unexpected error in UnsupportedIgnore mode: %v", err)
	}
	if warnBuf.Len() != 0 {
		t.Errorf("expected no warnings in ignore mode, got %q", warnBuf.String())
	}
}

func setupTestSettings(t *testing.T) (string, *perms.AgentPermissions) {
	t.Helper()
	dir := t.TempDir()
	target := filepath.Join(dir, "settings.local.json")
	initial := `{
  "enabledMcpjsonServers": ["gograph"],
  "permissions": {
    "defaultMode": "manual",
    "allow": ["Bash(git status)", "Bash(git push *)"],
    "ask": ["Bash(rm -rf *)"],
    "deny": ["Read(./.env)"]
  }
}
`
	if err := os.WriteFile(target, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}
	generated := &perms.AgentPermissions{
		Allow: []string{"Bash(git status)", "Bash(go test *)"},
		Deny:  []string{"Bash(git push *)", "Read(./.env)"},
	}
	return target, generated
}

func TestAnalyze(t *testing.T) {
	target, generated := setupTestSettings(t)
	doc, exists, err := perms.LoadSettings(target)
	if err != nil || !exists {
		t.Fatalf("LoadSettings failed: exists=%v err=%v", exists, err)
	}
	res, err := perms.Analyze(doc, generated)
	if err != nil {
		t.Fatal(err)
	}
	if res.Equal() {
		t.Fatal("expected drift")
	}
	if !slices.Equal(res.InYAMLOnly.Allow, []string{"Bash(go test *)"}) {
		t.Errorf("unexpected InYAMLOnly.Allow: %v", res.InYAMLOnly.Allow)
	}
	if !slices.Equal(res.InAgentOnly.Allow, []string{"Bash(git push *)"}) {
		t.Errorf("unexpected InAgentOnly.Allow: %v", res.InAgentOnly.Allow)
	}
	if len(res.Conflicts) != 1 {
		t.Errorf("expected 1 conflict, got %v", res.Conflicts)
	}
}

func TestMerge(t *testing.T) {
	target, generated := setupTestSettings(t)
	doc, _, err := perms.LoadSettings(target)
	if err != nil {
		t.Fatal(err)
	}
	var warnBuf bytes.Buffer
	if err := perms.Merge(doc, generated, perms.ConflictDenyWins, &warnBuf); err != nil {
		t.Fatal(err)
	}
	if err := doc.WriteAtomic(target, true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(target + ".bak"); err != nil {
		t.Errorf("expected backup file: %v", err)
	}

	mergedDoc, _, err := perms.LoadSettings(target)
	if err != nil {
		t.Fatal(err)
	}
	allow, ask, deny, err := mergedDoc.ExtractPermissions()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(allow, []string{"Bash(git status)", "Bash(go test *)"}) {
		t.Errorf("merged allow mismatch: %v", allow)
	}
	if !slices.Equal(ask, []string{"Bash(rm -rf *)"}) {
		t.Errorf("merged ask mismatch: %v", ask)
	}
	if !slices.Equal(deny, []string{"Read(./.env)", "Bash(git push *)"}) {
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
	doc, _, err := perms.LoadSettings(target)
	if err != nil {
		t.Fatal(err)
	}
	if err := perms.Replace(doc, generated, false); err != nil {
		t.Fatal(err)
	}
	_, askAfter, _, err := doc.ExtractPermissions()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(askAfter, []string{"Bash(rm -rf *)"}) {
		t.Errorf("expected ask preserved, got %v", askAfter)
	}

	if err := perms.Replace(doc, generated, true); err != nil {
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

	if err := os.WriteFile(globalPath, []byte(`{"permissions":{"allow":["Bash(git status)"],"deny":["Read(./.env)"]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(localPath, []byte(`{"permissions":{"allow":["Bash(go test *)"],"ask":["Bash(git push *)"]}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	g, err := perms.LoadShowScope(globalPath)
	if err != nil {
		t.Fatal(err)
	}
	l, err := perms.LoadShowScope(localPath)
	if err != nil {
		t.Fatal(err)
	}
	res := &perms.ShowResult{Global: g, Local: l}
	var buf bytes.Buffer
	if err := res.FormatText(&buf); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, want := range []string{
		"[global] Bash(git status)",
		"[local ] Bash(go test *)",
		"[local ] Bash(git push *)",
		"[global] Read(./.env)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("expected %q in output:\n%s", want, out)
		}
	}
}

func loadTrustedTestIR(t *testing.T) (string, *perms.IR) {
	t.Helper()
	dir := t.TempDir()
	f := writeTempYAML(t, dir, "trusted.yaml", `
allow:
  - name: workspace
    match: '^git\s+status$'
    permissions:
      - trusted_workspace('${WS}', '/opt/shared')
      - '!trusted_workspace("/opt/untrusted")'
`)
	cfg, err := perms.Load(t.Context(), []string{f}, perms.LoadOptions{
		Vars: map[string]string{"WS": "/workspace/repo"},
	})
	if err != nil {
		t.Fatal(err)
	}
	ir, err := perms.ExtractIR(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return dir, ir
}

func TestTrustedWorkspaceAgy(t *testing.T) {
	dir, ir := loadTrustedTestIR(t)
	got, err := perms.TranslateAgy(ir, perms.UnsupportedError, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.TrustedWorkspaces, []string{"/opt/shared", "/workspace/repo"}) {
		t.Errorf("unexpected Agy TrustedWorkspaces: %v", got.TrustedWorkspaces)
	}
	if !slices.Equal(got.UntrustedWorkspaces, []string{"/opt/untrusted"}) {
		t.Errorf("unexpected Agy UntrustedWorkspaces: %v", got.UntrustedWorkspaces)
	}

	target := filepath.Join(dir, "agy.json")
	if err := os.WriteFile(target, []byte(`{"trustedWorkspaces":["/opt/untrusted","/existing"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	doc, _, err := perms.LoadSettings(target)
	if err != nil {
		t.Fatal(err)
	}
	if err := perms.MergeAgyTrusted(doc, nil, got, perms.ConflictDenyWins, nil); err != nil {
		t.Fatal(err)
	}
	trusted, err := doc.ExtractTrustedWorkspaces()
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"/existing", "/opt/shared", "/workspace/repo"}
	if !slices.Equal(trusted, want) {
		t.Errorf("merged trustedWorkspaces mismatch:\n got: %v\nwant: %v", trusted, want)
	}
}

func TestTrustedWorkspaceClaude(t *testing.T) {
	dir, ir := loadTrustedTestIR(t)
	claudePerms, err := perms.TranslateClaude(ir, perms.UnsupportedError, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(claudePerms.TrustedWorkspaces, []string{"/opt/shared", "/workspace/repo"}) {
		t.Errorf("unexpected Claude TrustedWorkspaces: %v", claudePerms.TrustedWorkspaces)
	}

	claudeJSON := filepath.Join(dir, "claude.json")
	if err := os.WriteFile(claudeJSON, []byte(`{"numStartups":3,"projects":{"/opt/untrusted":{"hasTrustDialogAccepted":true,"lastCost":1.5}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	claudeDoc, _, err := perms.LoadSettings(claudeJSON)
	if err != nil {
		t.Fatal(err)
	}
	if err := perms.ApplyClaudeTrusted(claudeDoc, claudePerms, false, perms.ConflictDenyWins, nil); err != nil {
		t.Fatal(err)
	}
	cTrusted, err := claudeDoc.ExtractClaudeTrustedWorkspaces()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(cTrusted, []string{"/opt/shared", "/workspace/repo"}) {
		t.Errorf("claude trusted workspaces mismatch: %v", cTrusted)
	}
	raw, err := claudeDoc.MarshalIndent()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"numStartups"`) || !strings.Contains(string(raw), `"lastCost"`) {
		t.Errorf("expected unrelated ~/.claude.json fields preserved:\n%s", string(raw))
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
	cfg, err := perms.Load(t.Context(), []string{f}, perms.LoadOptions{
		ListVars: map[string][]string{
			"DIRS":       {"/a/**", "/b/file.txt"},
			"WORKSPACES": {"/ws/one/**", "/ws/two/"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	ir, err := perms.ExtractIR(cfg)
	if err != nil {
		t.Fatal(err)
	}
	got, err := perms.TranslateAgy(ir, perms.UnsupportedError, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.Allow, []string{"command(git status)", "read_file(/a/**)", "read_file(/b/file.txt)"}) {
		t.Errorf("unexpected Allow: %v", got.Allow)
	}
	if !slices.Equal(got.TrustedWorkspaces, []string{"/ws/one", "/ws/two"}) {
		t.Errorf("unexpected TrustedWorkspaces: %v", got.TrustedWorkspaces)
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
	cfg, err := perms.Load(t.Context(), []string{f1, f2, f3}, perms.LoadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	ir, err := perms.ExtractIR(cfg)
	if err != nil {
		t.Fatal(err)
	}
	got, err := perms.TranslateClaude(ir, perms.UnsupportedError, nil)
	if err != nil {
		t.Fatal(err)
	}
	wantAllow := []string{"Bash(git *)", "Bash(ls *)", "Bash(rm *)", "Read(//repo/**)"}
	wantDeny := []string{"Bash(git push *)", "Bash(rm -rf *)"}
	if !slices.Equal(got.Allow, wantAllow) {
		t.Errorf("merged Allow mismatch:\n got: %v\nwant: %v", got.Allow, wantAllow)
	}
	if !slices.Equal(got.Deny, wantDeny) {
		t.Errorf("merged Deny mismatch:\n got: %v\nwant: %v", got.Deny, wantDeny)
	}
}
