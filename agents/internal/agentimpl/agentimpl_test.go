// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package agentimpl_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"cloudeng.io/ai/agents/agentperms"
	"cloudeng.io/ai/agents/internal/agentimpl"
)

var spec = agentperms.SandboxSpec{
	Keys:    []string{"sandbox.enabled"},
	Scalars: map[string][]any{"sandbox.enabled": {true, false}},
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestMergeAndReplace(t *testing.T) {
	dir := t.TempDir()
	local := filepath.Join(dir, "local.json")
	state := filepath.Join(dir, "state.json")
	if err := os.WriteFile(local, []byte(`{"permissions":{"allow":["old"]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var reqs []agentimpl.TrustRequest
	hooks := agentimpl.Hooks{
		Sandbox: spec,
		ApplyTrusted: func(req agentimpl.TrustRequest) ([]agentimpl.Doc, error) {
			reqs = append(reqs, req)
			doc := agentperms.NewSettingsDoc()
			doc.SetTrustedWorkspaces(req.Generated.TrustedWorkspaces)
			return []agentimpl.Doc{{Path: state, Doc: doc}}, nil
		},
	}
	enabled := true
	generated := &agentperms.AgentPermissions{
		Allow:             []string{"new"},
		TrustedWorkspaces: []string{"/ws"},
		Sandbox:           agentperms.AppendBoolSandbox(nil, "sandbox.enabled", &enabled),
	}
	targets := agentperms.ScopeTargets{LocalPath: local, StatePath: state}

	if err := agentimpl.Merge(hooks, targets, generated, agentperms.ApplyOptions{LocalOnly: true}); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, local); !strings.Contains(got, `"old"`) || !strings.Contains(got, `"new"`) || !strings.Contains(got, `"enabled": true`) {
		t.Errorf("merge: unexpected local settings:\n%s", got)
	}
	if got := readFile(t, state); !strings.Contains(got, `"/ws"`) {
		t.Errorf("merge: extra document not written:\n%s", got)
	}

	if err := agentimpl.Replace(hooks, targets, generated, agentperms.ApplyOptions{LocalOnly: true, ConflictPolicy: agentperms.ConflictKeep}); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, local); strings.Contains(got, `"old"`) || !strings.Contains(got, `"new"`) {
		t.Errorf("replace: unexpected local settings:\n%s", got)
	}

	if len(reqs) != 2 {
		t.Fatalf("expected 2 trust requests, got %d", len(reqs))
	}
	if reqs[0].Replace || reqs[0].Policy != agentperms.ConflictDenyWins {
		t.Errorf("merge: unexpected request %+v", reqs[0])
	}
	// Replace always uses deny-wins.
	if !reqs[1].Replace || reqs[1].Policy != agentperms.ConflictDenyWins {
		t.Errorf("replace: unexpected request %+v", reqs[1])
	}
}

func TestNothingWrittenOnError(t *testing.T) {
	dir := t.TempDir()
	local := filepath.Join(dir, "local.json")
	hooks := agentimpl.Hooks{
		ApplyTrusted: func(agentimpl.TrustRequest) ([]agentimpl.Doc, error) {
			return nil, errors.New("oops")
		},
	}
	generated := &agentperms.AgentPermissions{Allow: []string{"new"}}
	targets := agentperms.ScopeTargets{LocalPath: local}
	if err := agentimpl.Merge(hooks, targets, generated, agentperms.ApplyOptions{LocalOnly: true}); err == nil || err.Error() != "oops" {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, err := os.Stat(local); !os.IsNotExist(err) {
		t.Errorf("settings should not have been written: %v", err)
	}
	if err := agentimpl.Merge(hooks, targets, generated, agentperms.ApplyOptions{LocalOnly: true, ConflictPolicy: "bogus"}); err == nil {
		t.Errorf("expected an error for an invalid policy")
	}
}

func TestDryRun(t *testing.T) {
	dir := t.TempDir()
	local := filepath.Join(dir, "local.json")
	hooks := agentimpl.Hooks{
		ApplyTrusted: func(agentimpl.TrustRequest) ([]agentimpl.Doc, error) {
			doc := agentperms.NewSettingsDoc()
			doc.Root()["extra"] = true
			return []agentimpl.Doc{{Path: filepath.Join(dir, "state.json"), Doc: doc}}, nil
		},
	}
	var out bytes.Buffer
	generated := &agentperms.AgentPermissions{Allow: []string{"new"}}
	if err := agentimpl.Merge(hooks, agentperms.ScopeTargets{LocalPath: local}, generated, agentperms.ApplyOptions{LocalOnly: true, DryRun: true, Stdout: &out}); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); !strings.Contains(got, `"new"`) || !strings.Contains(got, `"extra": true`) {
		t.Errorf("unexpected dry-run output:\n%s", got)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("dry run wrote files: %v", entries)
	}
}

func TestLoadScope(t *testing.T) {
	dir := t.TempDir()
	settings := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(settings, []byte(`{"trustedWorkspaces":["/b"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var gotState string
	hooks := agentimpl.Hooks{
		LoadTrusted: func(statePath string) ([]string, error) {
			gotState = statePath
			return []string{"/a", "/b"}, nil
		},
	}
	entry, err := agentimpl.LoadScope(hooks, settings, "")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(entry.TrustedWorkspaces, []string{"/b"}) || gotState != "" {
		t.Errorf("without a state path: got %v, %q", entry.TrustedWorkspaces, gotState)
	}
	entry, err = agentimpl.LoadScope(hooks, settings, "state")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(entry.TrustedWorkspaces, []string{"/a", "/b"}) || gotState != "state" {
		t.Errorf("with a state path: got %v, %q", entry.TrustedWorkspaces, gotState)
	}
}

func TestFormatGeneratedJSON(t *testing.T) {
	calls := 0
	hooks := agentimpl.Hooks{
		FormatTrusted: func(_ *agentperms.SettingsDoc, trusted []string) ([]*agentperms.SettingsDoc, error) {
			calls++
			extra := agentperms.NewSettingsDoc()
			extra.SetTrustedWorkspaces(trusted)
			return []*agentperms.SettingsDoc{extra}, nil
		},
	}
	var out bytes.Buffer
	if err := agentimpl.FormatGeneratedJSON(hooks, &out, &agentperms.AgentPermissions{Allow: []string{"a"}}); err != nil {
		t.Fatal(err)
	}
	if calls != 0 {
		t.Errorf("FormatTrusted called without trusted workspaces")
	}
	out.Reset()
	if err := agentimpl.FormatGeneratedJSON(hooks, &out, &agentperms.AgentPermissions{Allow: []string{"a"}, TrustedWorkspaces: []string{"/ws"}}); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); calls != 1 || !strings.Contains(got, `"a"`) || !strings.Contains(got, `"/ws"`) {
		t.Errorf("unexpected output (%d calls):\n%s", calls, got)
	}
}
