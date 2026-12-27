// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package claude_test

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"cloudeng.io/ai/agents/agentperms"
	"cloudeng.io/ai/agents/agentperms/claude"
)

func writeTempYAML(t *testing.T, dir, name, content string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func loadIR(t *testing.T, spec string) (*agentperms.IR, error) {
	t.Helper()
	f := writeTempYAML(t, t.TempDir(), "spec.yaml", spec)
	cfg, err := agentperms.Load(t.Context(), []string{f}, agentperms.LoadOptions{})
	if err != nil {
		return nil, err
	}
	return agentperms.ExtractIR(cfg)
}

func translate(t *testing.T, spec string, warnOut io.Writer) (*agentperms.AgentPermissions, error) {
	t.Helper()
	ir, err := loadIR(t, spec)
	if err != nil {
		t.Fatal(err)
	}
	return claude.New().Translate(ir, agentperms.UnsupportedError, warnOut)
}

func mustTranslate(t *testing.T, spec string) *agentperms.AgentPermissions {
	t.Helper()
	p, err := translate(t, spec, nil)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func newDoc(t *testing.T, contents string) *agentperms.SettingsDoc {
	t.Helper()
	doc, _, err := agentperms.LoadSettings(writeTempYAML(t, t.TempDir(), "settings.json", contents))
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func expectRules(t *testing.T, got *agentperms.AgentPermissions, allow, ask, deny []string) {
	t.Helper()
	for _, l := range []struct {
		name      string
		got, want []string
	}{
		{"allow", got.Allow, allow},
		{"ask", got.Ask, ask},
		{"deny", got.Deny, deny},
	} {
		if !slices.Equal(l.got, l.want) {
			t.Errorf("%s: got %v, want %v", l.name, l.got, l.want)
		}
	}
}

func expectErrorContaining(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("got error %v, want one containing %q", err, want)
	}
}

func expectJSON(t *testing.T, raw []byte, want string) {
	t.Helper()
	var g, w any
	if err := json.Unmarshal(raw, &g); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(g, w) {
		t.Errorf("got:\n%s\nwant:\n%s", raw, want)
	}
}

func TestLoadAndTranslate(t *testing.T) {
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

	cfg, err := agentperms.Load(t.Context(), []string{f1, f2}, agentperms.LoadOptions{
		Vars: map[string]string{"ROOT": "/workspace"},
	})
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	ir, err := agentperms.ExtractIR(cfg)
	if err != nil {
		t.Fatalf("ExtractIR failed: %v", err)
	}

	got, err := claude.New().Translate(ir, agentperms.UnsupportedError, nil)
	if err != nil {
		t.Fatalf("Translate failed: %v", err)
	}

	wantAllow := []string{
		"Bash(cat *)",
		"Bash(git status)",
		"Bash(go test *)",
		"Bash(ls -la)",
		"Edit(//workspace/src/**)",
		"Read(//workspace/docs/**)",
		"WebFetch(domain:pkg.go.dev)",
	}
	wantDeny := []string{
		"Bash(git push *)",
		"Read(//workspace/secrets/**)",
		"WebFetch(domain:evil.example.com)",
	}
	expectRules(t, got, wantAllow, nil, wantDeny)
}

func TestUnsupportedHandling(t *testing.T) {
	ir, err := loadIR(t, `
allow:
  - name: regex-file
    match: '^ls$'
    permissions:
      - read_regex('/tmp/.*')
  - name: nested
    match:
      program: git
      args: ['.*']
`)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := claude.New().Translate(ir, agentperms.UnsupportedError, nil); err == nil {
		t.Fatal("expected error in strict unsupported mode")
	}

	var warnBuf bytes.Buffer
	got, err := claude.New().Translate(ir, agentperms.UnsupportedWarn, &warnBuf)
	if err != nil {
		t.Fatalf("unexpected error in warn mode: %v", err)
	}
	if len(got.Allow) != 1 || got.Allow[0] != "Bash(ls)" {
		t.Errorf("unexpected Allow: %v", got.Allow)
	}
	if !strings.Contains(warnBuf.String(), "warning:") {
		t.Errorf("expected warnings, got %q", warnBuf.String())
	}

	warnBuf.Reset()
	if _, err := claude.New().Translate(ir, agentperms.UnsupportedIgnore, &warnBuf); err != nil {
		t.Fatalf("unexpected error in ignore mode: %v", err)
	}
	if warnBuf.Len() != 0 {
		t.Errorf("expected no output in ignore mode, got %q", warnBuf.String())
	}
}

func TestTrustedWorkspace(t *testing.T) {
	dir := t.TempDir()
	f := writeTempYAML(t, dir, "trusted.yaml", `
allow:
  - name: workspace
    match: '^git\s+status$'
    permissions:
      - trusted_workspace('${WS}', '/opt/shared')
      - '!trusted_workspace("/opt/untrusted")'
`)
	cfg, err := agentperms.Load(t.Context(), []string{f}, agentperms.LoadOptions{
		Vars: map[string]string{"WS": "/workspace/repo"},
	})
	if err != nil {
		t.Fatal(err)
	}
	ir, err := agentperms.ExtractIR(cfg)
	if err != nil {
		t.Fatal(err)
	}

	a := claude.New()
	got, err := a.Translate(ir, agentperms.UnsupportedError, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.TrustedWorkspaces, []string{"/opt/shared", "/workspace/repo"}) {
		t.Errorf("unexpected TrustedWorkspaces: %v", got.TrustedWorkspaces)
	}

	globalPath := filepath.Join(dir, "settings.json")
	claudeJSON := filepath.Join(dir, "claude.json")
	if err := os.WriteFile(claudeJSON, []byte(`{"numStartups":3,"projects":{"/opt/untrusted":{"hasTrustDialogAccepted":true,"lastCost":1.5}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	targets := agentperms.ScopeTargets{GlobalPath: globalPath, StatePath: claudeJSON}
	if err := a.Merge(targets, got, agentperms.ApplyOptions{
		GlobalOnly:     true,
		ConflictPolicy: agentperms.ConflictDenyWins,
	}); err != nil {
		t.Fatal(err)
	}

	entry, err := a.LoadScope(globalPath, claudeJSON)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(entry.TrustedWorkspaces, []string{"/opt/shared", "/workspace/repo"}) {
		t.Errorf("trusted workspaces mismatch: %v", entry.TrustedWorkspaces)
	}
	raw, err := os.ReadFile(claudeJSON)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"numStartups"`) || !strings.Contains(string(raw), `"lastCost"`) {
		t.Errorf("expected unrelated ~/.claude.json fields preserved:\n%s", string(raw))
	}
}

func TestWebSearchDenyIsRetained(t *testing.T) {
	for _, spec := range []string{
		"allow:\n  - match: '^a$'\n    permissions: ['!web_search()']\n  - match: '^b$'\n    permissions: ['web_search()']\n",
		"web:\n  search: allow\nallow:\n  - match: '^a$'\n    permissions: ['!web_search()']\n",
	} {
		got := mustTranslate(t, spec)
		if !slices.Contains(got.Deny, "WebSearch") {
			t.Errorf("deny is missing WebSearch: %+v", got)
		}
	}
}

func TestNetworkRules(t *testing.T) {
	const action = "allow:\n  - match: '^a$'\n    permissions: [\"netacl('n')\"]\n"
	got := mustTranslate(t, "network:\n  n:\n    domains:\n      allow: ['c.com']\n      deny: ['*.a.com', '.b.com']\n"+action)
	expectRules(t, got,
		[]string{"Bash(a)", "WebFetch(domain:c.com)"}, nil,
		[]string{"WebFetch(domain:*.a.com)", "WebFetch(domain:*.b.com)", "WebFetch(domain:b.com)"})

	_, err := translate(t, "network:\n  n:\n    urls:\n      deny_prefixes: ['https://a.com/x/']\n"+action, nil)
	expectErrorContaining(t, err, "url_prefix")
}

func TestMCPWildcards(t *testing.T) {
	got := mustTranslate(t, "mcp:\n  ask: ['git*/x']\n  deny: ['*']\n  allow: ['gh / x']\n")
	expectRules(t, got, []string{"mcp__gh__x"}, []string{"mcp__git*__x"}, []string{"mcp__*"})

	_, err := translate(t, "mcp:\n  allow: ['git*/x']\n", nil)
	expectErrorContaining(t, err, "allow rules")
}

func TestBashRules(t *testing.T) {
	for _, tc := range []struct {
		match, want string // want is prefixed with "error: " for an error.
	}{
		{`'^git\s+push\b'`, `Bash(git push *)`},
		{`'^git\s+push(\s+.*)?$'`, `Bash(git push *)`},
		{`'^git\s+push\s+.*'`, `Bash(git push *)`},
		{`'^git\s+status$'`, `Bash(git status)`},
		{`'^git\s+log'`, `Bash(git log*)`},
		{`'^git\s+log.*'`, `Bash(git log*)`},
		{`'^git\s+log.*$'`, `Bash(git log*)`},
		{`'^ls\s+-la$'`, `Bash(ls -la)`},
		{`'^chmod\s+u\+x\b'`, `Bash(chmod u+x *)`},
		{`'^git\s+(push|pull)\b'`, `error: not a literal`},
		{`'^a\*b$'`, `error: not a literal`},
		{`'git push'`, `error: must start with ^`},
		{`{program: git}`, `Bash(git *)`},
		{`{program: '^git$', args: [status]}`, `Bash(git status)`},
		{`{program: git, args: ['.*']}`, `error: not a literal`},
	} {
		got, err := translate(t, "deny:\n  - match: "+tc.match+"\n", nil)
		if msg, ok := strings.CutPrefix(tc.want, "error: "); ok {
			expectErrorContaining(t, err, msg)
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", tc.match, err)
			continue
		}
		if !slices.Equal(got.Deny, []string{tc.want}) {
			t.Errorf("%s: got %v, want %v", tc.match, got.Deny, tc.want)
		}
	}
}

func TestAskAndMCPAndWeb(t *testing.T) {
	got := mustTranslate(t, `
network:
  docs:
    domains:
      allow:
        - docs.example.com
ask:
  - name: git-push
    match: '^git\s+push\b'
    permissions:
      - read_glob('/secrets/**')
      - write_glob('/etc/**')
      - netacl('docs')
allow:
  - match: '^git\s+status$'
mcp:
  allow:
    - github/get_issue
    - gograph/*
  ask:
    - github/create_issue
  deny:
    - github/delete_repository
web:
  search: allow
`)
	wantAllow := []string{"Bash(git status)", "WebSearch", "mcp__github__get_issue", "mcp__gograph__*"}
	wantAsk := []string{"Bash(git push *)", "Edit(//etc/**)", "Read(//secrets/**)", "WebFetch(domain:docs.example.com)", "mcp__github__create_issue"}
	wantDeny := []string{"mcp__github__delete_repository"}
	expectRules(t, got, wantAllow, wantAsk, wantDeny)

	if _, err := translate(t, "mcp:\n  allow: ['*']\n", nil); err == nil {
		t.Fatal("expected error for mcp(*) in Claude strict mode")
	}
	if _, err := translate(t, "web:\n  execute_url:\n    allow: ['example.com']\n", nil); err == nil {
		t.Fatal("expected error for execute_url in Claude strict mode")
	}
}

func TestSandbox(t *testing.T) {
	const sandboxYAML = `
sandbox:
  claude:
    enabled: true
    fail_if_unavailable: true
    filesystem:
      deny_read: ['./.env']
    network:
      allowed_domains: ['pkg.go.dev']
`
	const existingClaudeSandbox = `{"sandbox":{
		"enabled": false,
		"other": 1,
		"filesystem": {"denyRead": ["~/.ssh"], "allowWrite": ["/old"]}}}`

	a := claude.New()
	generated := mustTranslate(t, sandboxYAML)

	dir := t.TempDir()
	localPath := writeTempYAML(t, dir, "local.json", existingClaudeSandbox)
	if err := a.Merge(agentperms.ScopeTargets{LocalPath: localPath}, generated, agentperms.ApplyOptions{
		LocalOnly:      true,
		ConflictPolicy: agentperms.ConflictDenyWins,
	}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(localPath)
	if err != nil {
		t.Fatal(err)
	}
	expectJSON(t, raw, `{"permissions":{},"sandbox":{"enabled":true,"failIfUnavailable":true,"other":1,
		"filesystem":{"denyRead":["~/.ssh","./.env"],"allowWrite":["/old"]},
		"network":{"allowedDomains":["pkg.go.dev"]}}}`)

	var out bytes.Buffer
	if err := a.FormatGeneratedJSON(&out, generated); err != nil {
		t.Fatal(err)
	}
	expectJSON(t, out.Bytes(), `{"permissions":{},"sandbox":{"enabled":true,"failIfUnavailable":true,
		"filesystem":{"denyRead":["./.env"]},"network":{"allowedDomains":["pkg.go.dev"]}}}`)

	for _, tc := range []struct{ spec, err string }{
		{"claude:\n    agent_mode: auto", "agent_mode"},
		{"claude:\n    filesystem: {deny_read: ['']}", "deny_read: empty path"},
		{"claude:\n    network: {allowed_domains: ['']}", "empty domain"},
		{"claude:\n    network: {allowed_domains: ['example.*']}", "wildcard"},
		{"claude:\n    network: {allowed_domains: ['https://a.com/']}", "not a URL"},
	} {
		_, err := translate(t, "sandbox:\n  "+tc.spec+"\n", nil)
		expectErrorContaining(t, err, tc.err)
	}

	var warnings bytes.Buffer
	if _, err := translate(t, "sandbox:\n  claude:\n    filesystem: {allow_write: ['./a/**', './b/*']}\n", &warnings); err != nil {
		t.Fatal(err)
	}
	if got := warnings.String(); !strings.Contains(got, "./b/*") || strings.Contains(got, "./a/**") {
		t.Errorf("unexpected warnings: %q", got)
	}
	_ = newDoc(t, "{}")
}

func TestReplaceTrustedWorkspaces(t *testing.T) {
	dir := t.TempDir()
	a := claude.New()
	generated := &agentperms.AgentPermissions{
		Allow:               []string{"Bash(ls *)"},
		TrustedWorkspaces:   []string{"/opt/shared", "/workspace/repo"},
		UntrustedWorkspaces: []string{"/opt/untrusted"},
	}
	local := filepath.Join(dir, "settings.local.json")
	claudeJSON := filepath.Join(dir, "claude.json")
	if err := os.WriteFile(claudeJSON, []byte(`{"numStartups":3,"projects":{
		"/opt/untrusted":{"hasTrustDialogAccepted":true},
		"/other":{"hasTrustDialogAccepted":true,"lastCost":1.5},
		"/opt/shared":{"hasTrustDialogAccepted":false}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	targets := agentperms.ScopeTargets{LocalPath: local, StatePath: claudeJSON}
	if err := a.Replace(targets, generated, agentperms.ApplyOptions{LocalOnly: true}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(claudeJSON)
	if err != nil {
		t.Fatal(err)
	}
	// Replace leaves exactly the generated workspaces trusted, while
	// preserving unrelated fields.
	expectJSON(t, raw, `{"numStartups":3,"projects":{
		"/opt/untrusted":{"hasTrustDialogAccepted":false},
		"/other":{"hasTrustDialogAccepted":false,"lastCost":1.5},
		"/opt/shared":{"hasTrustDialogAccepted":true},
		"/workspace/repo":{"hasTrustDialogAccepted":true}}}`)
	raw, err = os.ReadFile(local)
	if err != nil {
		t.Fatal(err)
	}
	expectJSON(t, raw, `{"permissions":{"allow":["Bash(ls *)"]}}`)
}

func TestMergeValidatesStateBeforeWriting(t *testing.T) {
	dir := t.TempDir()
	local := filepath.Join(dir, "settings.local.json")
	claudeJSON := filepath.Join(dir, "claude.json")
	if err := os.WriteFile(claudeJSON, []byte(`{"projects":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	generated := &agentperms.AgentPermissions{
		Allow:             []string{"Bash(ls *)"},
		TrustedWorkspaces: []string{"/workspace/repo"},
	}
	targets := agentperms.ScopeTargets{LocalPath: local, StatePath: claudeJSON}
	for _, apply := range []func(agentperms.ScopeTargets, *agentperms.AgentPermissions, agentperms.ApplyOptions) error{
		claude.New().Merge, claude.New().Replace,
	} {
		expectErrorContaining(t, apply(targets, generated, agentperms.ApplyOptions{LocalOnly: true}), "projects: expected object")
		if _, err := os.Stat(local); !os.IsNotExist(err) {
			t.Fatalf("settings file should not have been written: %v", err)
		}
	}
}
