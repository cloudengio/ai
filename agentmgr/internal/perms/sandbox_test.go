// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package perms_test

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"cloudeng.io/ai/agentmgr/internal/perms"
)

const sandboxSpec = `
sandbox:
  claude:
    enabled: true
    fail_if_unavailable: true
    filesystem:
      deny_read: ['./.env']
    network:
      allowed_domains: ['pkg.go.dev']
  agy:
    enabled: true
    tool_permission: always-proceed
    agent_mode: default
    allow_non_workspace_access: true
`

const existingClaudeSandbox = `{"sandbox":{
	"enabled": false,
	"other": 1,
	"filesystem": {"denyRead": ["~/.ssh"], "allowWrite": ["/old"]}}}`

const existingAgySandbox = `{"allowNonWorkspaceAccess": false, "toolPermission": "request-review", "agentMode": "auto"}`

func expectJSON(t *testing.T, doc *perms.SettingsDoc, want string) {
	t.Helper()
	raw, err := doc.MarshalIndent()
	if err != nil {
		t.Fatal(err)
	}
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

func TestApplySandbox(t *testing.T) {
	const (
		deny  = perms.ConflictDenyWins
		keep  = perms.ConflictKeep
		fails = perms.ConflictError
	)
	for _, tc := range []struct {
		name, agent, existing, global string
		replace                       bool
		policy                        perms.ConflictPolicy
		want, warning, err            string
	}{
		{
			name: "claude new", agent: "claude", existing: `{}`, policy: deny,
			want: `{"sandbox":{"enabled":true,"failIfUnavailable":true,
				"filesystem":{"denyRead":["./.env"]},"network":{"allowedDomains":["pkg.go.dev"]}}}`,
		},
		{
			name: "claude merge", agent: "claude", existing: existingClaudeSandbox, policy: deny,
			want: `{"sandbox":{"enabled":true,"failIfUnavailable":true,"other":1,
				"filesystem":{"denyRead":["~/.ssh","./.env"],"allowWrite":["/old"]},
				"network":{"allowedDomains":["pkg.go.dev"]}}}`,
		},
		{
			name: "claude replace", agent: "claude", existing: existingClaudeSandbox, replace: true, policy: deny,
			want: `{"sandbox":{"enabled":true,"failIfUnavailable":true,"other":1,
				"filesystem":{"denyRead":["./.env"]},"network":{"allowedDomains":["pkg.go.dev"]}}}`,
		},
		{
			name: "claude global lists", agent: "claude", existing: `{}`, policy: deny,
			global: `{"sandbox":{"filesystem":{"denyRead":["./.env"]},"network":{"allowedDomains":["pkg.go.dev"]}}}`,
			want:   `{"sandbox":{"enabled":true,"failIfUnavailable":true}}`,
		},
		{
			name: "claude malformed", agent: "claude", existing: `{"sandbox":"oops"}`, policy: deny,
			err: "sandbox: expected object, got string",
		},
		{
			name: "claude wrong type", agent: "claude", existing: `{"sandbox":{"enabled":"yes"}}`, policy: deny,
			err: "sandbox.enabled: expected bool, got string",
		},
		{
			name: "agy deny-wins", agent: "agy", existing: existingAgySandbox, policy: deny,
			want: `{"enableTerminalSandbox":true,"allowNonWorkspaceAccess":false,
				"toolPermission":"request-review","agentMode":""}`,
			warning: `keeping existing "toolPermission: request-review"`,
		},
		{
			name: "agy deny-wins, stricter global", agent: "agy", existing: `{}`, global: existingAgySandbox, policy: deny,
			want:    `{"enableTerminalSandbox":true,"agentMode":""}`,
			warning: `keeping existing "allowNonWorkspaceAccess: false"`,
		},
		{
			name: "agy keep", agent: "agy", existing: existingAgySandbox, policy: keep,
			want: `{"enableTerminalSandbox":true,"allowNonWorkspaceAccess":true,
				"toolPermission":"always-proceed","agentMode":""}`,
			warning: "less strict",
		},
		{
			name: "agy error", agent: "agy", existing: existingAgySandbox, policy: fails,
			err: "is less strict than existing",
		},
		{
			name: "agy replace", agent: "agy", existing: existingAgySandbox, replace: true, policy: deny,
			want: `{"enableTerminalSandbox":true,"allowNonWorkspaceAccess":true,
				"toolPermission":"always-proceed","agentMode":""}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := newDoc(t, tc.existing)
			var global *perms.SettingsDoc
			if tc.global != "" {
				global = newDoc(t, tc.global)
			}
			var warnings bytes.Buffer
			err := perms.ApplySandbox(doc, global, mustTranslate(t, tc.agent, sandboxSpec), tc.replace, tc.policy, &warnings)
			if tc.err != "" {
				expectErrorContaining(t, err, tc.err)
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			expectJSON(t, doc, tc.want)
			if !strings.Contains(warnings.String(), tc.warning) || (tc.warning == "" && warnings.Len() != 0) {
				t.Errorf("got warnings %q, want %q", warnings.String(), tc.warning)
			}
		})
	}

	// Settings are left alone when there is no sandbox section for the agent.
	doc := newDoc(t, existingClaudeSandbox)
	generated := mustTranslate(t, "claude", "sandbox:\n  agy:\n    enabled: true\n")
	if err := perms.ApplySandbox(doc, nil, generated, true, deny, nil); err != nil {
		t.Fatal(err)
	}
	expectJSON(t, doc, existingClaudeSandbox)
}

func sandboxScope(t *testing.T, agent, contents string) *perms.ShowScopeEntry {
	t.Helper()
	e, err := perms.LoadShowScope(agent, writeTempYAML(t, t.TempDir(), "settings.json", contents))
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func TestAnalyzeSandbox(t *testing.T) {
	generated := mustTranslate(t, "claude", sandboxSpec)
	local := sandboxScope(t, "claude", existingClaudeSandbox)

	res := perms.AnalyzeScopes(nil, local, generated)
	if res.Equal() {
		t.Error("expected differences")
	}
	var out bytes.Buffer
	if err := res.FormatText(&out, false); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"[local ] sandbox.enabled: false",
		"[local ] sandbox.filesystem.allowWrite: /old",
		"    sandbox.enabled: true",
		"    sandbox.filesystem.denyRead: ./.env",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in:\n%s", want, out.String())
		}
	}

	// The local value overrides the global one and lists are combined.
	global := sandboxScope(t, "claude", `{"sandbox":{"enabled":false,"filesystem":{"denyRead":["./.env"]}}}`)
	local = sandboxScope(t, "claude", `{"sandbox":{"enabled":true,"failIfUnavailable":true,"network":{"allowedDomains":["pkg.go.dev"]}}}`)
	if res := perms.AnalyzeScopes(global, local, generated); !res.Equal() {
		t.Errorf("expected no differences: %+v", res)
	}
	out.Reset()
	if err := perms.FormatUnified(&out, global, local, generated); err != nil {
		t.Fatal(err)
	}
	if out.Len() != 0 {
		t.Errorf("unexpected diff:\n%s", out.String())
	}
	if err := perms.FormatUnified(&out, global, nil, generated); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`-    "sandbox.enabled": false`, `+    "sandbox.enabled": true`} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in:\n%s", want, out.String())
		}
	}
}

func TestShowSandbox(t *testing.T) {
	generated := mustTranslate(t, "claude", sandboxSpec)
	var out bytes.Buffer
	if err := perms.FormatGeneratedText(&out, generated); err != nil {
		t.Fatal(err)
	}
	res := &perms.ShowResult{Local: sandboxScope(t, "claude", existingClaudeSandbox)}
	if err := res.FormatText(&out); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"  sandbox.filesystem.denyRead: ./.env",
		"[local ] sandbox.filesystem.denyRead: ~/.ssh",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in:\n%s", want, out.String())
		}
	}
	if strings.Contains(out.String(), "toolPermission") {
		t.Errorf("unexpected agy setting for claude:\n%s", out.String())
	}

	out.Reset()
	if err := perms.FormatGeneratedJSON(&out, "claude", generated); err != nil {
		t.Fatal(err)
	}
	expectJSON(t, newDoc(t, out.String()), `{"permissions":{},"sandbox":{"enabled":true,"failIfUnavailable":true,
		"filesystem":{"denyRead":["./.env"]},"network":{"allowedDomains":["pkg.go.dev"]}}}`)
}

func TestSandboxValidation(t *testing.T) {
	for _, tc := range []struct{ spec, err string }{
		{"agy:\n    agent_mode: bogus", "agent_mode"},
		{"agy:\n    tool_permission: bogus", "tool_permission"},
		{"agy:\n    filesystem: {deny_read: [a]}", "filesystem"}, // not supported by agy
		{"claude:\n    agent_mode: auto", "agent_mode"},          // not supported by claude
		{"claude:\n    filesystem: {deny_read: ['']}", "deny_read: empty path"},
		{"claude:\n    network: {allowed_domains: ['']}", "empty domain"},
		{"claude:\n    network: {allowed_domains: ['example.*']}", "wildcard"},
		{"claude:\n    network: {allowed_domains: ['https://a.com/']}", "not a URL"},
	} {
		_, err := loadIR(t, "sandbox:\n  "+tc.spec+"\n")
		expectErrorContaining(t, err, tc.err)
	}
	for _, spec := range []string{
		"agy:\n    tool_permission: strict\n    agent_mode: accept-edits",
		"claude:\n    network: {allowed_domains: ['*.a.com', 'b.com:443', '[::1]:443']}",
	} {
		if _, err := loadIR(t, "sandbox:\n  "+spec+"\n"); err != nil {
			t.Errorf("%s: %v", spec, err)
		}
	}

	var warnings bytes.Buffer
	if _, err := translate(t, "claude", "sandbox:\n  claude:\n    filesystem: {allow_write: ['./a/**', './b/*']}\n", &warnings); err != nil {
		t.Fatal(err)
	}
	if got := warnings.String(); !strings.Contains(got, "./b/*") || strings.Contains(got, "./a/**") {
		t.Errorf("unexpected warnings: %q", got)
	}
}
