// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package perms

import (
	"encoding/json"
	"fmt"
	"io"
)

// ShowScopeEntry holds the permissions loaded from a single config scope.
type ShowScopeEntry struct {
	Path              string          `json:"path"`
	Exists            bool            `json:"exists"`
	Allow             []string        `json:"allow,omitempty"`
	Ask               []string        `json:"ask,omitempty"`
	Deny              []string        `json:"deny,omitempty"`
	TrustedWorkspaces []string        `json:"trustedWorkspaces,omitempty"`
	Sandbox           SandboxSettings `json:"sandbox,omitempty"`
}

// ShowResult holds the global and/or local permissions for display.
type ShowResult struct {
	Global *ShowScopeEntry `json:"global,omitempty"`
	Local  *ShowScopeEntry `json:"local,omitempty"`
}

// LoadShowScope loads a settings file for agent and extracts its permission lists
// and sandbox settings.
func LoadShowScope(agent, path string) (*ShowScopeEntry, error) {
	doc, exists, err := LoadSettings(path)
	if err != nil {
		return nil, err
	}
	allow, ask, deny, err := doc.ExtractPermissions()
	if err != nil {
		return nil, err
	}
	trusted, err := doc.ExtractTrustedWorkspaces()
	if err != nil {
		return nil, err
	}
	sandbox, err := doc.ExtractSandbox(agent)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &ShowScopeEntry{
		Path:              path,
		Exists:            exists,
		Allow:             allow,
		Ask:               ask,
		Deny:              deny,
		TrustedWorkspaces: trusted,
		Sandbox:           sandbox,
	}, nil
}

// FormatText writes a human-readable view of the permissions, tagging each
// rule with [global] or [local].
func (r *ShowResult) FormatText(w io.Writer) error {
	if err := writeScopeHeader(w, "global", r.Global); err != nil {
		return err
	}
	if err := writeScopeHeader(w, "local", r.Local); err != nil {
		return err
	}
	hasRules := false
	for _, kind := range []string{"allow", "ask", "deny", "trustedWorkspaces", "sandbox"} {
		entries := r.taggedEntries(kind)
		if len(entries) == 0 {
			continue
		}
		hasRules = true
		if _, err := fmt.Fprintf(w, "\n%s:\n", kind); err != nil {
			return err
		}
		for _, e := range entries {
			if _, err := fmt.Fprintf(w, "  [%-6s] %s\n", e.scope, e.rule); err != nil {
				return err
			}
		}
	}
	if !hasRules {
		_, err := fmt.Fprintln(w, "\nno permissions configured")
		return err
	}
	return nil
}

func writeScopeHeader(w io.Writer, label string, entry *ShowScopeEntry) error {
	if entry == nil {
		return nil
	}
	if !entry.Exists {
		_, err := fmt.Fprintf(w, "%-7s %s (not found)\n", label+":", entry.Path)
		return err
	}
	_, err := fmt.Fprintf(w, "%-7s %s\n", label+":", entry.Path)
	return err
}

type taggedRule struct {
	scope string
	rule  string
}

func (r *ShowResult) taggedEntries(kind string) []taggedRule {
	var out []taggedRule
	appendScope := func(scope string, entry *ShowScopeEntry) {
		if entry == nil {
			return
		}
		var rules []string
		switch kind {
		case "allow":
			rules = entry.Allow
		case "ask":
			rules = entry.Ask
		case "deny":
			rules = entry.Deny
		case "trustedWorkspaces":
			rules = entry.TrustedWorkspaces
		case "sandbox":
			rules = entry.Sandbox.Entries()
		}
		for _, rule := range rules {
			out = append(out, taggedRule{scope: scope, rule: rule})
		}
	}
	appendScope("global", r.Global)
	appendScope("local", r.Local)
	return out
}

// FormatJSON writes the ShowResult as indented JSON to w.
func (r *ShowResult) FormatJSON(w io.Writer) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(r)
}

// FormatGeneratedText writes translated agent permissions in human-readable form.
func FormatGeneratedText(w io.Writer, generated *AgentPermissions) error {
	hasRules := false
	for _, section := range []struct {
		name  string
		items []string
	}{
		{"allow", generated.Allow},
		{"ask", generated.Ask},
		{"deny", generated.Deny},
		{"trustedWorkspaces", generated.TrustedWorkspaces},
		{"sandbox", generated.Sandbox.Entries()},
	} {
		if len(section.items) == 0 {
			continue
		}
		hasRules = true
		if _, err := fmt.Fprintf(w, "%s:\n", section.name); err != nil {
			return err
		}
		for _, item := range section.items {
			if _, err := fmt.Fprintf(w, "  %s\n", item); err != nil {
				return err
			}
		}
	}
	if !hasRules {
		_, err := fmt.Fprintln(w, "no permissions configured")
		return err
	}
	return nil
}

// FormatGeneratedJSON writes translated agent permissions in the agent's
// settings.json format.
func FormatGeneratedJSON(w io.Writer, agent string, generated *AgentPermissions) error {
	doc := &SettingsDoc{root: map[string]any{}}
	doc.SetPermissions(generated.Allow, generated.Ask, generated.Deny)
	if agent == "agy" && len(generated.TrustedWorkspaces) > 0 {
		doc.SetTrustedWorkspaces(generated.TrustedWorkspaces)
	}
	if err := ApplySandbox(doc, nil, generated, true, ConflictDenyWins, nil); err != nil {
		return err
	}
	b, err := doc.MarshalIndent()
	if err != nil {
		return err
	}
	if agent == "claude" && len(generated.TrustedWorkspaces) > 0 {
		claudeDoc := &SettingsDoc{root: map[string]any{}}
		for _, p := range generated.TrustedWorkspaces {
			if err := claudeDoc.SetClaudeProjectTrust(p, true); err != nil {
				return err
			}
		}
		cb, err := claudeDoc.MarshalIndent()
		if err != nil {
			return err
		}
		b = append(b, cb...)
	}
	_, err = w.Write(b)
	return err
}
