// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package agentperms_test

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"cloudeng.io/ai/agents/agentperms"
)

func loadIR(t *testing.T, spec string) (*agentperms.IR, error) {
	t.Helper()
	f := writeTempYAML(t, t.TempDir(), "spec.yaml", spec)
	cfg, err := agentperms.Load(t.Context(), []string{f}, agentperms.LoadOptions{})
	if err != nil {
		return nil, err
	}
	return agentperms.ExtractIR(cfg)
}

func newDoc(t *testing.T, contents string) *agentperms.SettingsDoc {
	t.Helper()
	doc, _, err := agentperms.LoadSettings(writeTempYAML(t, t.TempDir(), "settings.json", contents))
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func extract(t *testing.T, doc *agentperms.SettingsDoc) *agentperms.AgentPermissions {
	t.Helper()
	allow, ask, deny, err := doc.ExtractPermissions()
	if err != nil {
		t.Fatal(err)
	}
	return &agentperms.AgentPermissions{Allow: allow, Ask: ask, Deny: deny}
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

func TestMergeConflictPolicies(t *testing.T) {
	const denied = `{"permissions":{"deny":["R"]}}`
	existingDeny := map[string]string{"existing": denied, "global": "{}"}
	globalDeny := map[string]string{"existing": "{}", "global": denied}
	for _, kind := range []string{"allow", "ask"} {
		generated := &agentperms.AgentPermissions{Allow: []string{"R"}}
		if kind == "ask" {
			generated = &agentperms.AgentPermissions{Ask: []string{"R"}}
		}
		for _, scope := range []string{"existing", "global"} {
			t.Run(kind+"/"+scope, func(t *testing.T) {
				merge := func(policy agentperms.ConflictPolicy) (*agentperms.AgentPermissions, string, error) {
					doc, global := newDoc(t, existingDeny[scope]), newDoc(t, globalDeny[scope])
					var warnings bytes.Buffer
					err := agentperms.MergeWithGlobal(doc, global, generated, policy, &warnings)
					return extract(t, doc), warnings.String(), err
				}

				got, warnings, err := merge(agentperms.ConflictDenyWins)
				if err != nil {
					t.Fatal(err)
				}
				expectRules(t, got, nil, nil, extract(t, newDoc(t, existingDeny[scope])).Deny)
				if want := "skipping generated " + kind; !strings.Contains(warnings, want) {
					t.Errorf("deny-wins: got warnings %q, want %q", warnings, want)
				}

				got, _, err = merge(agentperms.ConflictKeep)
				if err != nil {
					t.Fatal(err)
				}
				expectRules(t, got, generated.Allow, generated.Ask, extract(t, newDoc(t, existingDeny[scope])).Deny)

				_, _, err = merge(agentperms.ConflictError)
				expectErrorContaining(t, err, scope+" deny and generated "+kind)
			})
		}
	}
}

func TestMergeNotices(t *testing.T) {
	var warnings bytes.Buffer
	doc := newDoc(t, `{"permissions":{"allow":["A"],"ask":["B"]}}`)
	generated := &agentperms.AgentPermissions{Ask: []string{"A"}, Deny: []string{"B"}}
	if err := agentperms.Merge(doc, generated, agentperms.ConflictDenyWins, &warnings); err != nil {
		t.Fatal(err)
	}
	expectRules(t, extract(t, doc), []string{"A"}, []string{"A"}, []string{"B"})
	for _, want := range []string{
		`rule "A" is in both allow and ask`,
		`removing "B" from ask`,
	} {
		if !strings.Contains(warnings.String(), want) {
			t.Errorf("missing %q in %q", want, warnings.String())
		}
	}
}

func TestReplaceAsk(t *testing.T) {
	const existing = `{"permissions":{"ask":["OLD"]}}`
	withAsk := &agentperms.AgentPermissions{Ask: []string{"NEW"}}
	for _, tc := range []struct {
		name      string
		global    string
		generated *agentperms.AgentPermissions
		clearAsk  bool
		want      []string
	}{
		{"none generated", "{}", &agentperms.AgentPermissions{}, false, []string{"OLD"}},
		{"none generated, clear", "{}", &agentperms.AgentPermissions{}, true, nil},
		{"generated", "{}", withAsk, false, []string{"NEW"}},
		{"generated, clear", "{}", withAsk, true, []string{"NEW"}},
		{"already global", `{"permissions":{"ask":["NEW"]}}`, withAsk, false, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := newDoc(t, existing)
			if err := agentperms.ReplaceWithGlobal(doc, newDoc(t, tc.global), tc.generated, tc.clearAsk, nil); err != nil {
				t.Fatal(err)
			}
			expectRules(t, extract(t, doc), nil, tc.want, nil)
		})
	}
}

func TestAnalyzeAsk(t *testing.T) {
	generated := &agentperms.AgentPermissions{Ask: []string{"R"}, TrustedWorkspaces: []string{"/w"}}
	same := &agentperms.ShowScopeEntry{Exists: true, Ask: []string{"R"}, TrustedWorkspaces: []string{"/w"}}
	if res := agentperms.AnalyzeScopes(nil, same, generated); !res.Equal() {
		t.Errorf("expected no differences: %+v", res)
	}
	var out bytes.Buffer
	if err := agentperms.FormatUnified(&out, nil, same, generated); err != nil {
		t.Fatal(err)
	}
	if out.Len() != 0 {
		t.Errorf("unexpected diff: %s", out.String())
	}

	res := agentperms.AnalyzeScopes(nil, &agentperms.ShowScopeEntry{Exists: true, Allow: []string{"R"}}, generated)
	if len(res.Conflicts) != 1 || !strings.Contains(res.Conflicts[0], "allow, yaml: ask") {
		t.Errorf("unexpected conflicts: %v", res.Conflicts)
	}
}

func TestTrustedWorkspaceInAsk(t *testing.T) {
	ir, err := loadIR(t, "ask:\n  - match: '^a$'\n    permissions: [\"trusted_workspace('/x')\"]\n")
	if err != nil {
		t.Fatal(err)
	}
	err = agentperms.ReportDiagnostics(ir.Diagnostics, agentperms.UnsupportedError, nil)
	expectErrorContaining(t, err, "trusted_workspace cannot be used in an ask rule")
}

func TestBrowserTargetValidation(t *testing.T) {
	for _, target := range []string{"https://example.com", "https://", "example.com/path", "*.", "exam*ple.com", " "} {
		for _, spec := range []string{
			"web:\n  execute_url:\n    allow: ['" + target + "']\n",
			"allow:\n  - match: '^a$'\n    permissions: [\"download_url('" + target + "')\"]\n",
		} {
			if _, err := loadIR(t, spec); err == nil {
				t.Errorf("expected an error for %q in:\n%s", target, spec)
			}
		}
	}
}

func TestMCPValidation(t *testing.T) {
	_, err := loadIR(t, "mcp:\n  allow: ['a/b/c']\n")
	expectErrorContaining(t, err, "mcp: invalid")
	if err != nil && strings.Contains(err.Error(), "mcp: mcp:") {
		t.Errorf("duplicate prefix: %v", err)
	}
}
