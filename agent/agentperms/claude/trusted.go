// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package claude

import (
	"fmt"
	"io"
	"slices"

	"cloudeng.io/ai/agent/agentperms"
)

func applyTrusted(claudeDoc *agentperms.SettingsDoc, generated *agentperms.AgentPermissions, replace bool, policy agentperms.ConflictPolicy, warnOut io.Writer) error {
	if len(generated.TrustedWorkspaces) == 0 && len(generated.UntrustedWorkspaces) == 0 {
		return nil
	}
	existing, err := extractTrustedProjects(claudeDoc)
	if err != nil {
		return err
	}
	untrustedSet := toSet(generated.UntrustedWorkspaces)
	trustedSet := toSet(generated.TrustedWorkspaces)

	if err := checkTrustConflicts(existing, generated.TrustedWorkspaces, untrustedSet, policy, warnOut); err != nil {
		return err
	}
	if err := clearUntrusted(claudeDoc, existing, generated.UntrustedWorkspaces, trustedSet, untrustedSet, replace, policy); err != nil {
		return err
	}
	for _, p := range generated.TrustedWorkspaces {
		if untrustedSet[p] {
			continue
		}
		if err := setProjectTrust(claudeDoc, p, true); err != nil {
			return err
		}
	}
	return nil
}

func clearUntrusted(claudeDoc *agentperms.SettingsDoc, existing, untrusted []string, trustedSet, untrustedSet map[string]bool, replace bool, policy agentperms.ConflictPolicy) error {
	if replace {
		for _, p := range existing {
			if !trustedSet[p] || untrustedSet[p] {
				if err := setProjectTrust(claudeDoc, p, false); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if policy == agentperms.ConflictDenyWins {
		for _, p := range untrusted {
			if err := setProjectTrust(claudeDoc, p, false); err != nil {
				return err
			}
		}
	}
	return nil
}

func checkTrustConflicts(existing, genTrusted []string, untrustedSet map[string]bool, policy agentperms.ConflictPolicy, warnOut io.Writer) error {
	for _, p := range existing {
		if !untrustedSet[p] {
			continue
		}
		if policy == agentperms.ConflictError {
			return fmt.Errorf("conflict: trusted workspace %q in ~/.claude.json is negated by !trusted_workspace", p)
		}
	}
	for _, p := range genTrusted {
		if !untrustedSet[p] {
			continue
		}
		switch policy {
		case agentperms.ConflictError:
			return fmt.Errorf("conflict: workspace %q is both trusted and untrusted", p)
		case agentperms.ConflictDenyWins:
			agentperms.Warnf(warnOut, "warning: skipping trusted_workspace(%q) because !trusted_workspace(%q) is set\n", p, p)
		}
	}
	return nil
}

// extractTrustedProjects returns sorted project paths in ~/.claude.json
// that have hasTrustDialogAccepted set to true.
func extractTrustedProjects(d *agentperms.SettingsDoc) ([]string, error) {
	rawProjects, ok := d.Root()["projects"]
	if !ok || rawProjects == nil {
		return nil, nil
	}
	pmap, ok := rawProjects.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("projects: expected object, got %T", rawProjects)
	}
	var out []string
	for path, rawEntry := range pmap {
		entry, ok := rawEntry.(map[string]any)
		if !ok {
			continue
		}
		if accepted, ok := entry["hasTrustDialogAccepted"].(bool); ok && accepted {
			out = append(out, path)
		}
	}
	slices.Sort(out)
	return out, nil
}

// setProjectTrust sets hasTrustDialogAccepted for path in root["projects"],
// preserving all other fields on both root and the project entry.
func setProjectTrust(d *agentperms.SettingsDoc, projectPath string, accepted bool) error {
	root := d.Root()
	var pmap map[string]any
	if raw, ok := root["projects"]; ok && raw != nil {
		var isMap bool
		pmap, isMap = raw.(map[string]any)
		if !isMap {
			return fmt.Errorf("projects: expected object, got %T", raw)
		}
	} else {
		pmap = map[string]any{}
	}
	var entry map[string]any
	if rawEntry, ok := pmap[projectPath]; ok && rawEntry != nil {
		var isMap bool
		entry, isMap = rawEntry.(map[string]any)
		if !isMap {
			return fmt.Errorf("projects[%q]: expected object, got %T", projectPath, rawEntry)
		}
	} else {
		entry = map[string]any{}
	}
	entry["hasTrustDialogAccepted"] = accepted
	pmap[projectPath] = entry
	root["projects"] = pmap
	return nil
}

func toSet(items []string) map[string]bool {
	s := make(map[string]bool, len(items))
	for _, item := range items {
		s[item] = true
	}
	return s
}
