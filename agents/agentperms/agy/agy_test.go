// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package agy_test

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
	"cloudeng.io/ai/agents/agentperms/agy"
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
	return agy.New().Translate(ir, agentperms.UnsupportedError, warnOut)
}

func mustTranslate(t *testing.T, spec string) *agentperms.AgentPermissions {
	t.Helper()
	p, err := translate(t, spec, nil)
	if err != nil {
		t.Fatal(err)
	}
	return p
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

func TestTranslate(t *testing.T) {
	got := mustTranslate(t, `
permissions:
  ro:
    - read_glob('/data/**')
    - '!read_glob("/data/private/**")'
apply_permissions:
  ro: [all]
network:
  docs:
    domains:
      allow:
        - go.dev
    urls:
      allow_prefixes:
        - https://pkg.go.dev/
deny:
  - name: no-rm-rf
    match: '^rm\s+-rf\b'
allow:
  - name: git-status
    match: '^git\s+status$'
    permissions:
      - netacl('docs')
  - name: go-cmd
    match: '^go\s+version\b'
`)
	wantAllow := []string{
		"command(go version)",
		`command(regex:git\s+status\z)`,
		"read_file(/data)",
		"read_url(go.dev)",
		"read_url(pkg.go.dev)",
	}
	wantDeny := []string{
		"command(rm -rf)",
		"read_file(/data/private)",
	}
	expectRules(t, got, wantAllow, nil, wantDeny)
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

	a := agy.New()
	got, err := a.Translate(ir, agentperms.UnsupportedError, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.TrustedWorkspaces, []string{"/opt/shared", "/workspace/repo"}) {
		t.Errorf("unexpected TrustedWorkspaces: %v", got.TrustedWorkspaces)
	}

	target := filepath.Join(dir, "agy.json")
	if err := os.WriteFile(target, []byte(`{"trustedWorkspaces":["/opt/untrusted","/existing"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := a.Merge(agentperms.ScopeTargets{LocalPath: target}, got, agentperms.ApplyOptions{
		LocalOnly:      true,
		ConflictPolicy: agentperms.ConflictDenyWins,
	}); err != nil {
		t.Fatal(err)
	}
	entry, err := a.LoadScope(target, "")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"/existing", "/opt/shared", "/workspace/repo"}
	if !slices.Equal(entry.TrustedWorkspaces, want) {
		t.Errorf("merged trustedWorkspaces mismatch:\n got: %v\nwant: %v", entry.TrustedWorkspaces, want)
	}
}

func TestBrowserTargets(t *testing.T) {
	got := mustTranslate(t, "web:\n  execute_url:\n    allow: ['*', '*.a.com', 'https://b.com/']\n")
	expectRules(t, got, []string{"execute_url(*)", "execute_url(a.com)", "execute_url(b.com)"}, nil, nil)
}

func TestCommandRules(t *testing.T) {
	for _, tc := range []struct {
		match       string
		allow, deny string
	}{
		{`'^git\s+push\b'`, `command(git push)`, `command(git push)`},
		{`'^git\s+push\b.*'`, `command(git push)`, `command(git push)`},
		{`'^git\s+push(\s+.*)?$'`, `command(git push)`, `command(git push)`},
		{`'^git push\s+.*'`, `command(git push)`, `command(git push)`},
		{`'^git\s+status$'`, `command(regex:git\s+status\z)`, `command(git status)`},
		{`'^ls$'`, `command(regex:ls\z)`, `command(ls)`},
		{`'^git\s+log'`, `command(git log)`, `command(regex:'git' '(?:log).*')`},
		{`'^chmod\s+u\+x\b'`, `command(chmod u+x)`, `command(chmod u+x)`},
		{`'^git\s+(push|pull)\b'`, `command(regex:'git' '(pu(?:sh|ll))')`, `command(regex:'git' '(pu(?:sh|ll))')`},
		{`'^rm\s+-[a-z]*f\b'`, `command(regex:'rm' '-[a-z]*f')`, `command(regex:'rm' '-[a-z]*f')`},
		{`'^x\s+[a-z]+$'`, `command(regex:x\s+[a-z]+\z)`, `command(regex:'x' '[a-z]+')`},
		{`'^echo\s+a;b\b'`, `command(regex:'echo' 'a;b')`, `command(regex:'echo' 'a;b')`},
		{`'^x\s+\S+$'`, `error: shell metacharacters`, `command(regex:'x' '[^\t\n\f\r ]+')`},
		{`'^x\s+.+\b'`, `error: whitespace`, `error: whitespace`},
		{`'git push'`, `error: must start with ^`, `error: must start with ^`},
		{`'^a$|^b$'`, `error: must start with ^`, `error: must start with ^`},
		{`'^git\s+.*--force'`, `error: only supported at the end`, `error: only supported at the end`},
		{`'^a\bb'`, `error: \b must be followed`, `error: \b must be followed`},
		{`{program: git}`, `command(git)`, `command(git)`},
		{`{program: git, args: []}`, `command(regex:git\z)`, `command(git)`},
		{`{program: git, args: [status]}`, `command(regex:git\s+status\z)`, `command(git status)`},
		{`{program: git, args: [push, '.*']}`, `error: shell metacharacters`, `command(regex:'git' 'push' '(?-s:.*)')`},
		{`{program: 'g.t'}`, `error: whitespace or a quote`, `command(regex:'(?-s:g.t)')`},
	} {
		for _, list := range []string{"allow", "deny"} {
			want := tc.allow
			if list == "deny" {
				want = tc.deny
			}
			got, err := translate(t, list+":\n  - match: "+tc.match+"\n", nil)
			if msg, ok := strings.CutPrefix(want, "error: "); ok {
				expectErrorContaining(t, err, msg)
				continue
			}
			if err != nil {
				t.Errorf("%v: %s: %v", list, tc.match, err)
				continue
			}
			rules := got.Allow
			if list == "deny" {
				rules = got.Deny
			}
			if !slices.Equal(rules, []string{want}) {
				t.Errorf("%v: %s: got %v, want %v", list, tc.match, rules, want)
			}
		}
	}
}

func TestFileAndURLRules(t *testing.T) {
	file := func(list, expr string) string {
		return list + ":\n  - match: '^other$'\n    permissions: [\"" + expr + "\"]\n"
	}
	for _, tc := range []struct {
		spec string
		want []string
		err  string
	}{
		{spec: file("allow", "read_glob('/a/**')"), want: []string{"read_file(/a)"}},
		{spec: file("allow", "write_glob('/a/b.txt')"), want: []string{"write_file(/a/b.txt)"}},
		{spec: file("allow", "!read_glob('/**')"), want: []string{"read_file(/)"}},
		{spec: file("allow", "read_glob('/a/*.go')"), err: "cannot express the glob"},
		{spec: file("allow", "exec_glob('/bin/ls')"), want: []string{"command(/bin/ls)"}},
		{spec: file("allow", "exec_glob('/opt/**')"), want: []string{`command(regex:'/opt/[^\t\n\f\r \x27]+')`}},
		{spec: file("allow", "!exec_glob('/usr/bin/*')"), want: []string{`command(regex:'/usr/bin/[^\t\n\f\r \x27/]+')`}},
		{spec: "web:\n  execute_url:\n    allow: ['*.a.com', '.b.com', 'https://c.com/']\n",
			want: []string{"execute_url(a.com)", "execute_url(b.com)", "execute_url(c.com)"}},
		{spec: "web:\n  execute_url:\n    deny: ['https://c.com/x/']\n", want: []string{"execute_url(c.com)"}},
		{spec: "web:\n  execute_url:\n    allow: ['https://c.com/x/']\n", err: "cannot allow only the URLs"},
	} {
		got, err := translate(t, tc.spec, nil)
		if tc.err != "" {
			expectErrorContaining(t, err, tc.err)
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", tc.spec, err)
			continue
		}
		rules := slices.DeleteFunc(slices.Concat(got.Allow, got.Deny), func(r string) bool { return r == `command(regex:other\z)` })
		if !slices.Equal(rules, tc.want) {
			t.Errorf("%s: got %v, want %v", tc.spec, rules, tc.want)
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
    - '*'
    - github/get_issue
  ask:
    - github/create_issue
  deny:
    - github/delete_repository
web:
  execute_url:
    allow:
      - pkg.go.dev
  download_url:
    deny:
      - evil.example.com
`)
	wantAllow := []string{`command(regex:git\s+status\z)`, "execute_url(pkg.go.dev)", "mcp(*)", "mcp(github/get_issue)"}
	wantAsk := []string{"command(git push)", "mcp(github/create_issue)", "read_file(/secrets)", "read_url(docs.example.com)", "write_file(/etc)"}
	wantDeny := []string{"download_url(evil.example.com)", "mcp(github/delete_repository)"}
	expectRules(t, got, wantAllow, wantAsk, wantDeny)

	if _, err := translate(t, "web:\n  search: allow\n", nil); err == nil {
		t.Fatal("expected error for web.search in agy strict mode")
	}
}

func TestSandbox(t *testing.T) {
	const sandboxYAML = `
sandbox:
  agy:
    enabled: true
    tool_permission: always-proceed
    agent_mode: default
    allow_non_workspace_access: true
`
	const existingAgySandbox = `{"allowNonWorkspaceAccess": false, "toolPermission": "request-review", "agentMode": "auto"}`

	a := agy.New()
	generated := mustTranslate(t, sandboxYAML)

	dir := t.TempDir()
	localPath := writeTempYAML(t, dir, "local.json", existingAgySandbox)
	var warnings bytes.Buffer
	if err := a.Merge(agentperms.ScopeTargets{LocalPath: localPath}, generated, agentperms.ApplyOptions{
		LocalOnly:      true,
		ConflictPolicy: agentperms.ConflictDenyWins,
		WarnOut:        &warnings,
	}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(localPath)
	if err != nil {
		t.Fatal(err)
	}
	expectJSON(t, raw, `{"permissions":{},"enableTerminalSandbox":true,"allowNonWorkspaceAccess":false,"toolPermission":"request-review","agentMode":""}`)
	if !strings.Contains(warnings.String(), `keeping existing "toolPermission: request-review"`) {
		t.Errorf("unexpected warnings: %q", warnings.String())
	}

	var out bytes.Buffer
	if err := a.FormatGeneratedJSON(&out, generated); err != nil {
		t.Fatal(err)
	}
	expectJSON(t, out.Bytes(), `{"permissions":{},"enableTerminalSandbox":true,"allowNonWorkspaceAccess":true,"toolPermission":"always-proceed","agentMode":""}`)

	for _, tc := range []struct{ spec, err string }{
		{"agy:\n    agent_mode: bogus", "agent_mode"},
		{"agy:\n    tool_permission: bogus", "tool_permission"},
		{"agy:\n    filesystem: {deny_read: [a]}", "filesystem"},
	} {
		_, err := translate(t, "sandbox:\n  "+tc.spec+"\n", nil)
		expectErrorContaining(t, err, tc.err)
	}
}

func TestReplaceTrustedWorkspaces(t *testing.T) {
	dir := t.TempDir()
	a := agy.New()
	global := filepath.Join(dir, "global.json")
	local := filepath.Join(dir, "local.json")
	if err := os.WriteFile(global, []byte(`{"trustedWorkspaces":["/opt/shared"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(local, []byte(`{"trustedWorkspaces":["/existing"],"other":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	generated := &agentperms.AgentPermissions{
		Allow:               []string{"command(ls)"},
		TrustedWorkspaces:   []string{"/opt/shared", "/opt/untrusted", "/workspace/repo"},
		UntrustedWorkspaces: []string{"/opt/untrusted"},
	}
	if err := a.Replace(agentperms.ScopeTargets{GlobalPath: global, LocalPath: local}, generated, agentperms.ApplyOptions{}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(local)
	if err != nil {
		t.Fatal(err)
	}
	expectJSON(t, raw, `{"other":1,"permissions":{"allow":["command(ls)"]},"trustedWorkspaces":["/workspace/repo"]}`)
}
