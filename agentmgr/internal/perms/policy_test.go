// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package perms_test

import (
	"bytes"
	"io"
	"slices"
	"strings"
	"testing"

	"cloudeng.io/ai/agentmgr/internal/perms"
)

func loadIR(t *testing.T, spec string) (*perms.IR, error) {
	t.Helper()
	f := writeTempYAML(t, t.TempDir(), "spec.yaml", spec)
	cfg, err := perms.Load(t.Context(), []string{f}, perms.LoadOptions{})
	if err != nil {
		return nil, err
	}
	return perms.ExtractIR(cfg)
}

func translate(t *testing.T, agent, spec string, warnOut io.Writer) (*perms.AgentPermissions, error) {
	t.Helper()
	ir, err := loadIR(t, spec)
	if err != nil {
		t.Fatal(err)
	}
	if agent == "agy" {
		return perms.TranslateAgy(ir, perms.UnsupportedError, warnOut)
	}
	return perms.TranslateClaude(ir, perms.UnsupportedError, warnOut)
}

func mustTranslate(t *testing.T, agent, spec string) *perms.AgentPermissions {
	t.Helper()
	p, err := translate(t, agent, spec, nil)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func newDoc(t *testing.T, contents string) *perms.SettingsDoc {
	t.Helper()
	doc, _, err := perms.LoadSettings(writeTempYAML(t, t.TempDir(), "settings.json", contents))
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func extract(t *testing.T, doc *perms.SettingsDoc) *perms.AgentPermissions {
	t.Helper()
	allow, ask, deny, err := doc.ExtractPermissions()
	if err != nil {
		t.Fatal(err)
	}
	return &perms.AgentPermissions{Allow: allow, Ask: ask, Deny: deny}
}

func expectRules(t *testing.T, got *perms.AgentPermissions, allow, ask, deny []string) {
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

func TestWebSearchDenyIsRetained(t *testing.T) {
	for _, spec := range []string{
		"allow:\n  - match: '^a$'\n    permissions: ['!web_search()']\n  - match: '^b$'\n    permissions: ['web_search()']\n",
		"web:\n  search: allow\nallow:\n  - match: '^a$'\n    permissions: ['!web_search()']\n",
	} {
		got := mustTranslate(t, "claude", spec)
		if !slices.Contains(got.Deny, "WebSearch") {
			t.Errorf("deny is missing WebSearch: %+v", got)
		}
	}
}

func TestMergeConflictPolicies(t *testing.T) {
	const denied = `{"permissions":{"deny":["R"]}}`
	existingDeny := map[string]string{"existing": denied, "global": "{}"}
	globalDeny := map[string]string{"existing": "{}", "global": denied}
	for _, kind := range []string{"allow", "ask"} {
		generated := &perms.AgentPermissions{Allow: []string{"R"}}
		if kind == "ask" {
			generated = &perms.AgentPermissions{Ask: []string{"R"}}
		}
		for _, scope := range []string{"existing", "global"} {
			t.Run(kind+"/"+scope, func(t *testing.T) {
				merge := func(policy perms.ConflictPolicy) (*perms.AgentPermissions, string, error) {
					doc, global := newDoc(t, existingDeny[scope]), newDoc(t, globalDeny[scope])
					var warnings bytes.Buffer
					err := perms.MergeWithGlobal(doc, global, generated, policy, &warnings)
					return extract(t, doc), warnings.String(), err
				}

				got, warnings, err := merge(perms.ConflictDenyWins)
				if err != nil {
					t.Fatal(err)
				}
				expectRules(t, got, nil, nil, extract(t, newDoc(t, existingDeny[scope])).Deny)
				if want := "skipping generated " + kind; !strings.Contains(warnings, want) {
					t.Errorf("deny-wins: got warnings %q, want %q", warnings, want)
				}

				got, _, err = merge(perms.ConflictKeep)
				if err != nil {
					t.Fatal(err)
				}
				expectRules(t, got, generated.Allow, generated.Ask, extract(t, newDoc(t, existingDeny[scope])).Deny)

				_, _, err = merge(perms.ConflictError)
				expectErrorContaining(t, err, scope+" deny and generated "+kind)
			})
		}
	}
}

func TestMergeNotices(t *testing.T) {
	var warnings bytes.Buffer
	doc := newDoc(t, `{"permissions":{"allow":["A"],"ask":["B"]}}`)
	generated := &perms.AgentPermissions{Ask: []string{"A"}, Deny: []string{"B"}}
	if err := perms.Merge(doc, generated, perms.ConflictDenyWins, &warnings); err != nil {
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
	withAsk := &perms.AgentPermissions{Ask: []string{"NEW"}}
	for _, tc := range []struct {
		name      string
		global    string
		generated *perms.AgentPermissions
		clearAsk  bool
		want      []string
	}{
		{"none generated", "{}", &perms.AgentPermissions{}, false, []string{"OLD"}},
		{"none generated, clear", "{}", &perms.AgentPermissions{}, true, nil},
		{"generated", "{}", withAsk, false, []string{"NEW"}},
		{"generated, clear", "{}", withAsk, true, []string{"NEW"}},
		{"already global", `{"permissions":{"ask":["NEW"]}}`, withAsk, false, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := newDoc(t, existing)
			if err := perms.ReplaceWithGlobal(doc, newDoc(t, tc.global), tc.generated, tc.clearAsk, nil); err != nil {
				t.Fatal(err)
			}
			expectRules(t, extract(t, doc), nil, tc.want, nil)
		})
	}
}

func TestAnalyzeAsk(t *testing.T) {
	generated := &perms.AgentPermissions{Ask: []string{"R"}, TrustedWorkspaces: []string{"/w"}}
	same := &perms.ShowScopeEntry{Exists: true, Ask: []string{"R"}, TrustedWorkspaces: []string{"/w"}}
	if res := perms.AnalyzeScopes(nil, same, generated); !res.Equal() {
		t.Errorf("expected no differences: %+v", res)
	}
	var out bytes.Buffer
	if err := perms.FormatUnified(&out, nil, same, generated); err != nil {
		t.Fatal(err)
	}
	if out.Len() != 0 {
		t.Errorf("unexpected diff: %s", out.String())
	}

	res := perms.AnalyzeScopes(nil, &perms.ShowScopeEntry{Exists: true, Allow: []string{"R"}}, generated)
	if len(res.Conflicts) != 1 || !strings.Contains(res.Conflicts[0], "allow, yaml: ask") {
		t.Errorf("unexpected conflicts: %v", res.Conflicts)
	}
}

func TestBrowserTargets(t *testing.T) {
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
	got := mustTranslate(t, "agy", "web:\n  execute_url:\n    allow: ['*', '*.a.com', 'https://b.com/']\n")
	expectRules(t, got, []string{"execute_url(*)", "execute_url(a.com)", "execute_url(b.com)"}, nil, nil)
}

func TestClaudeNetworkRules(t *testing.T) {
	const action = "allow:\n  - match: '^a$'\n    permissions: [\"netacl('n')\"]\n"
	got := mustTranslate(t, "claude", "network:\n  n:\n    domains:\n      allow: ['c.com']\n      deny: ['*.a.com', '.b.com']\n"+action)
	expectRules(t, got,
		[]string{"Bash(a)", "WebFetch(domain:c.com)"}, nil,
		[]string{"WebFetch(domain:*.a.com)", "WebFetch(domain:*.b.com)", "WebFetch(domain:b.com)"})

	_, err := translate(t, "claude", "network:\n  n:\n    urls:\n      deny_prefixes: ['https://a.com/x/']\n"+action, nil)
	expectErrorContaining(t, err, "url_prefix")
}

func TestClaudeMCPWildcards(t *testing.T) {
	got := mustTranslate(t, "claude", "mcp:\n  ask: ['git*/x']\n  deny: ['*']\n  allow: ['gh / x']\n")
	expectRules(t, got, []string{"mcp__gh__x"}, []string{"mcp__git*__x"}, []string{"mcp__*"})

	_, err := translate(t, "claude", "mcp:\n  allow: ['git*/x']\n", nil)
	expectErrorContaining(t, err, "allow rules")

	_, err = loadIR(t, "mcp:\n  allow: ['a/b/c']\n")
	expectErrorContaining(t, err, "mcp: invalid")
	if err != nil && strings.Contains(err.Error(), "mcp: mcp:") {
		t.Errorf("duplicate prefix: %v", err)
	}
}

func TestTrustedWorkspaceInAsk(t *testing.T) {
	_, err := translate(t, "claude", "ask:\n  - match: '^a$'\n    permissions: [\"trusted_workspace('/x')\"]\n", nil)
	expectErrorContaining(t, err, "trusted_workspace cannot be used in an ask rule")
}

func TestAgyCommandRules(t *testing.T) {
	for _, tc := range []struct {
		match       string // YAML for the match.
		allow, deny string // the rules generated; prefixed with "error: " for an error.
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
			got, err := translate(t, "agy", list+":\n  - match: "+tc.match+"\n", nil)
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

func TestAgyFileAndURLRules(t *testing.T) {
	file := func(list, expr string) string {
		return list + ":\n  - match: '^other$'\n    permissions: [\"" + expr + "\"]\n"
	}
	for _, tc := range []struct {
		spec string
		want []string // the generated allow or deny rules, excluding the one for ^other$.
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
		got, err := translate(t, "agy", tc.spec, nil)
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

func TestClaudeBashRules(t *testing.T) {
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
		got, err := translate(t, "claude", "deny:\n  - match: "+tc.match+"\n", nil)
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
