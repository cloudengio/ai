// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package agentperms_test

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"cloudeng.io/ai/agents/agentperms"
)

var testSandboxSpec = agentperms.SandboxSpec{
	Keys: []string{"sandbox.enabled", "sandbox.mode", "sandbox.denyRead"},
	Scalars: map[string][]any{
		"sandbox.enabled": {true, false},
		"sandbox.mode":    {"strict", "relaxed", "off"},
	},
}

func expectJSON(t *testing.T, doc *agentperms.SettingsDoc, want string) {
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
		deny  = agentperms.ConflictDenyWins
		keep  = agentperms.ConflictKeep
		fails = agentperms.ConflictError
	)
	generated := &agentperms.AgentPermissions{
		Sandbox: agentperms.SandboxSettings{
			{Key: "sandbox.enabled", Value: true},
			{Key: "sandbox.mode", Value: "off"},
			{Key: "sandbox.denyRead", Value: []string{"./.env"}},
		},
	}
	const existing = `{"sandbox":{"enabled":false,"mode":"strict","other":1,"denyRead":["~/.ssh"]}}`

	for _, tc := range []struct {
		name, existing, global string
		replace                bool
		policy                 agentperms.ConflictPolicy
		want, warning, err     string
	}{
		{
			name: "new", existing: `{}`, policy: deny,
			want: `{"sandbox":{"enabled":true,"mode":"off","denyRead":["./.env"]}}`,
		},
		{
			name: "deny-wins", existing: existing, policy: deny,
			want:    `{"sandbox":{"enabled":true,"mode":"strict","other":1,"denyRead":["~/.ssh","./.env"]}}`,
			warning: `keeping existing "sandbox.mode: strict"`,
		},
		{
			name: "deny-wins stricter global", existing: `{}`, global: `{"sandbox":{"mode":"strict"}}`, policy: deny,
			want:    `{"sandbox":{"enabled":true,"denyRead":["./.env"]}}`,
			warning: `keeping existing "sandbox.mode: strict"`,
		},
		{
			name: "keep", existing: existing, policy: keep,
			want:    `{"sandbox":{"enabled":true,"mode":"off","other":1,"denyRead":["~/.ssh","./.env"]}}`,
			warning: "less strict",
		},
		{
			name: "error", existing: existing, policy: fails,
			err: "is less strict than existing",
		},
		{
			name: "replace", existing: existing, replace: true, policy: deny,
			want: `{"sandbox":{"enabled":true,"mode":"off","other":1,"denyRead":["./.env"]}}`,
		},
		{
			name: "global lists", existing: `{}`, global: `{"sandbox":{"denyRead":["./.env"]}}`, policy: deny,
			want: `{"sandbox":{"enabled":true,"mode":"off"}}`,
		},
		{
			name: "malformed", existing: `{"sandbox":"oops"}`, policy: deny,
			err: "sandbox: expected object, got string",
		},
		{
			name: "wrong type", existing: `{"sandbox":{"enabled":"yes"}}`, policy: deny,
			err: "sandbox.enabled: expected bool, got string",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := newDoc(t, tc.existing)
			var global *agentperms.SettingsDoc
			if tc.global != "" {
				global = newDoc(t, tc.global)
			}
			var warnings bytes.Buffer
			err := agentperms.ApplySandbox(doc, global, testSandboxSpec, generated, tc.replace, tc.policy, &warnings)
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
}

func TestAnalyzeAndShowSandbox(t *testing.T) {
	generated := &agentperms.AgentPermissions{
		Sandbox: agentperms.SandboxSettings{
			{Key: "sandbox.enabled", Value: true},
			{Key: "sandbox.denyRead", Value: []string{"./.env"}},
		},
	}
	scope := func(contents string) *agentperms.ShowScopeEntry {
		e, err := agentperms.LoadShowScope(writeTempYAML(t, t.TempDir(), "settings.json", contents), testSandboxSpec)
		if err != nil {
			t.Fatal(err)
		}
		return e
	}

	global := scope(`{"sandbox":{"enabled":false}}`)
	local := scope(`{"sandbox":{"enabled":true,"denyRead":["./.env"]}}`)
	if res := agentperms.AnalyzeScopes(global, local, generated); !res.Equal() {
		t.Errorf("expected no differences: %+v", res)
	}

	doc, err := agentperms.BuildGeneratedDoc(testSandboxSpec, generated)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := agentperms.FormatGeneratedJSONDocs(&out, doc); err != nil {
		t.Fatal(err)
	}
	expectJSON(t, newDoc(t, out.String()), `{"permissions":{},"sandbox":{"enabled":true,"denyRead":["./.env"]}}`)
}
