// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package agentperms_test

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"cloudeng.io/ai/agents/agentperms"
	"cloudeng.io/cmdutil/permissions"
)

func TestConflictPolicyNormalize(t *testing.T) {
	for _, tc := range []struct {
		in, want agentperms.ConflictPolicy
		err      bool
	}{
		{"", agentperms.ConflictDenyWins, false},
		{agentperms.ConflictDenyWins, agentperms.ConflictDenyWins, false},
		{agentperms.ConflictKeep, agentperms.ConflictKeep, false},
		{agentperms.ConflictError, agentperms.ConflictError, false},
		{"bogus", "", true},
	} {
		got, err := tc.in.Normalize()
		if (err != nil) != tc.err || got != tc.want {
			t.Errorf("%q: got %q, %v, want %q, error %v", tc.in, got, err, tc.want, tc.err)
		}
	}
}

// TestZeroConflictPolicyIsDenyWins verifies that an unset policy never loosens
// existing permissions or sandbox settings.
func TestZeroConflictPolicyIsDenyWins(t *testing.T) {
	doc := newDoc(t, `{"permissions":{"deny":["Bash(rm *)"]},"sandbox":{"mode":"strict"}}`)
	generated := &agentperms.AgentPermissions{
		Allow:   []string{"Bash(rm *)", "Read(*)"},
		Sandbox: agentperms.SandboxSettings{{Key: "sandbox.mode", Value: "off"}},
	}
	if err := agentperms.MergeWithGlobal(doc, nil, generated, "", nil); err != nil {
		t.Fatal(err)
	}
	expectRules(t, extract(t, doc), []string{"Read(*)"}, nil, []string{"Bash(rm *)"})
	if err := agentperms.ApplySandbox(doc, nil, testSandboxSpec, generated, false, "", nil); err != nil {
		t.Fatal(err)
	}
	expectJSON(t, doc, `{"permissions":{"allow":["Read(*)"],"deny":["Bash(rm *)"]},"sandbox":{"mode":"strict"}}`)

	expectErrorContaining(t, agentperms.MergeWithGlobal(doc, nil, generated, "bogus", nil), "invalid conflict policy")
	expectErrorContaining(t, agentperms.ApplySandbox(doc, nil, testSandboxSpec, generated, false, "bogus", nil), "invalid conflict policy")
}

func TestWriteOrPrintNilWriter(t *testing.T) {
	out, err := os.Create(filepath.Join(t.TempDir(), "stdout"))
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	stdout := os.Stdout
	os.Stdout = out
	defer func() { os.Stdout = stdout }()

	doc := newDoc(t, `{"a":1}`)
	if err := agentperms.WriteOrPrint(doc, "unused", true, false, nil); err != nil {
		t.Fatal(err)
	}
	os.Stdout = stdout
	if _, err := out.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(out)
	if err != nil {
		t.Fatal(err)
	}
	if want := "{\n  \"a\": 1\n}\n"; string(got) != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func trustedDoc(t *testing.T, paths ...string) *agentperms.SettingsDoc {
	t.Helper()
	doc := agentperms.NewSettingsDoc()
	doc.SetTrustedWorkspaces(paths)
	return doc
}

func trustedOf(t *testing.T, doc *agentperms.SettingsDoc) []string {
	t.Helper()
	paths, err := doc.ExtractTrustedWorkspaces()
	if err != nil {
		t.Fatal(err)
	}
	return paths
}

func TestMergeTrustedWorkspaces(t *testing.T) {
	generated := &agentperms.AgentPermissions{
		TrustedWorkspaces:   []string{"/global", "/new", "/neg"},
		UntrustedWorkspaces: []string{"/neg", "/old"},
	}
	for _, tc := range []struct {
		name    string
		policy  agentperms.ConflictPolicy
		want    []string
		warning string
		err     string
	}{
		{name: "default", policy: "", want: []string{"/existing", "/new"}, warning: `skipping trusted_workspace("/neg")`},
		{name: "deny-wins", policy: agentperms.ConflictDenyWins, want: []string{"/existing", "/new"}},
		{name: "keep", policy: agentperms.ConflictKeep, want: []string{"/existing", "/old", "/new"}},
		{name: "error", policy: agentperms.ConflictError, err: `trusted workspace "/old" is negated`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := trustedDoc(t, "/existing", "/old")
			var warn bytes.Buffer
			err := agentperms.MergeTrustedWorkspaces(doc, trustedDoc(t, "/global"), generated, tc.policy, &warn)
			if tc.err != "" {
				expectErrorContaining(t, err, tc.err)
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := trustedOf(t, doc); !slices.Equal(got, tc.want) {
				t.Errorf("got %v, want %v", got, tc.want)
			}
			if !strings.Contains(warn.String(), tc.warning) {
				t.Errorf("warnings %q do not contain %q", warn.String(), tc.warning)
			}
		})
	}

	// Without trusted_workspace rules the document is untouched.
	doc := trustedDoc(t, "/existing")
	if err := agentperms.MergeTrustedWorkspaces(doc, nil, &agentperms.AgentPermissions{}, "", nil); err != nil {
		t.Fatal(err)
	}
	if got := trustedOf(t, doc); !slices.Equal(got, []string{"/existing"}) {
		t.Errorf("got %v", got)
	}
}

func TestReplaceTrustedWorkspaces(t *testing.T) {
	generated := &agentperms.AgentPermissions{
		TrustedWorkspaces:   []string{"/global", "/new", "/neg"},
		UntrustedWorkspaces: []string{"/neg"},
	}
	doc := trustedDoc(t, "/existing")
	if err := agentperms.ReplaceTrustedWorkspaces(doc, trustedDoc(t, "/global"), generated); err != nil {
		t.Fatal(err)
	}
	if got := trustedOf(t, doc); !slices.Equal(got, []string{"/new"}) {
		t.Errorf("got %v, want [/new]", got)
	}

	doc = trustedDoc(t, "/existing")
	if err := agentperms.ReplaceTrustedWorkspaces(doc, nil, &agentperms.AgentPermissions{}); err != nil {
		t.Fatal(err)
	}
	if got := trustedOf(t, doc); !slices.Equal(got, []string{"/existing"}) {
		t.Errorf("got %v, want [/existing]", got)
	}

	doc = trustedDoc(t, "/existing")
	if err := agentperms.ReplaceTrustedWorkspaces(doc, nil, &agentperms.AgentPermissions{UntrustedWorkspaces: []string{"/existing"}}); err != nil {
		t.Fatal(err)
	}
	if got := trustedOf(t, doc); len(got) != 0 {
		t.Errorf("got %v, want none", got)
	}
}

func TestFormatUnified(t *testing.T) {
	local := &agentperms.ShowScopeEntry{Exists: true, Allow: []string{"a"}}
	var out bytes.Buffer
	if err := agentperms.FormatUnified(&out, nil, local, &agentperms.AgentPermissions{Allow: []string{"a"}}); err != nil {
		t.Fatal(err)
	}
	if out.Len() != 0 {
		t.Errorf("expected no output for identical permissions, got:\n%s", out.String())
	}
	generated := &agentperms.AgentPermissions{Allow: []string{"a", "b"}, Deny: []string{"c"}}
	if err := agentperms.FormatUnified(&out, nil, local, generated); err != nil {
		t.Fatal(err)
	}
	want := `--- existing
+++ generated
 {
   "allow": [
-    "a"
+    "a",
+    "b"
+  ],
+  "deny": [
+    "c"
   ]
 }
`
	if got := out.String(); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestNestedActionIsFlattened(t *testing.T) {
	ir, err := loadIR(t, `
allow:
  - name: git
    match: '^git\s+status$'
    permissions:
      - action('^ls\b')
      - '!action("^rm\b")'
`)
	if err != nil {
		t.Fatal(err)
	}
	var got []agentperms.CommandRule
	for _, c := range ir.Commands {
		if c.Match.Command == `^ls\b` || c.Match.Command == `^rm\b` {
			got = append(got, c)
		}
	}
	want := []agentperms.CommandRule{
		{Mode: agentperms.ModeAllow, Name: "git", Match: permissions.ActionMatch{Command: `^ls\b`, Raw: `^ls\b`}},
		{Mode: agentperms.ModeDeny, Name: "git", Match: permissions.ActionMatch{Command: `^rm\b`, Raw: `^rm\b`}},
	}
	if !slices.EqualFunc(got, want, func(a, b agentperms.CommandRule) bool {
		return a.Mode == b.Mode && a.Name == b.Name && a.Match.Command == b.Match.Command
	}) {
		t.Errorf("got %+v, want %+v", got, want)
	}
	if len(ir.Diagnostics) != 2 || !strings.Contains(ir.Diagnostics[0].Reason, "flattened") {
		t.Errorf("unexpected diagnostics: %v", ir.Diagnostics)
	}
}

func TestSandboxSettingsMarshalJSON(t *testing.T) {
	b, err := json.Marshal(agentperms.SandboxSettings{
		{Key: "sandbox.enabled", Value: true},
		{Key: "sandbox.denyRead", Value: []string{}},
		{Key: "sandbox.allowRead", Value: []string{"/x"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(b), `{"sandbox.allowRead":["/x"],"sandbox.enabled":true}`; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

func TestFindRepoRelative(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, ".git"), 0o750); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(root, "a", "b")
	if err := os.MkdirAll(sub, 0o750); err != nil {
		t.Fatal(err)
	}
	rel := filepath.Join(".claude", "settings.local.json")
	t.Chdir(sub)

	// Not present anywhere: the repository root is used.
	if got, want := agentperms.FindRepoRelative(rel), filepath.Join(root, rel); got != want {
		t.Errorf("got %q, want %q", got, want)
	}

	// Present in an intermediate directory: the nearest one is used.
	mid := filepath.Join(root, "a", rel)
	if err := os.MkdirAll(filepath.Dir(mid), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mid, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := agentperms.FindRepoRelative(rel); got != mid {
		t.Errorf("got %q, want %q", got, mid)
	}

	// Outside of any repository rel is returned unchanged.
	t.Chdir(t.TempDir())
	if got := agentperms.FindRepoRelative(rel); got != rel {
		t.Errorf("got %q, want %q", got, rel)
	}
}
