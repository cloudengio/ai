// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package agy

import (
	"fmt"
	"io"

	"cloudeng.io/ai/agent/agentperms"
)

func mergeTrusted(doc, globalDoc *agentperms.SettingsDoc, generated *agentperms.AgentPermissions, policy agentperms.ConflictPolicy, warnOut io.Writer) error {
	if len(generated.TrustedWorkspaces) == 0 && len(generated.UntrustedWorkspaces) == 0 {
		return nil
	}
	existing, err := doc.ExtractTrustedWorkspaces()
	if err != nil {
		return err
	}
	var globalSet map[string]bool
	if globalDoc != nil {
		gTrusted, err := globalDoc.ExtractTrustedWorkspaces()
		if err != nil {
			return err
		}
		globalSet = toSet(gTrusted)
	}
	untrustedSet := toSet(generated.UntrustedWorkspaces)
	if policy == agentperms.ConflictError {
		for _, p := range existing {
			if untrustedSet[p] {
				return fmt.Errorf("conflict: trusted workspace %q is negated by !trusted_workspace", p)
			}
		}
	}
	if policy == agentperms.ConflictDenyWins {
		existing = filterOut(existing, untrustedSet)
	}
	var toAdd []string
	for _, p := range generated.TrustedWorkspaces {
		if untrustedSet[p] {
			if policy == agentperms.ConflictError {
				return fmt.Errorf("conflict: workspace %q is both trusted and untrusted", p)
			}
			agentperms.Warnf(warnOut, "warning: skipping trusted_workspace(%q) because !trusted_workspace(%q) is set\n", p, p)
			continue
		}
		if globalSet[p] {
			continue
		}
		toAdd = append(toAdd, p)
	}
	doc.SetTrustedWorkspaces(mergeSlices(existing, toAdd))
	return nil
}

func replaceTrusted(doc, globalDoc *agentperms.SettingsDoc, generated *agentperms.AgentPermissions) error {
	if len(generated.TrustedWorkspaces) == 0 && len(generated.UntrustedWorkspaces) == 0 {
		return nil
	}
	untrustedSet := toSet(generated.UntrustedWorkspaces)
	var gSet map[string]bool
	if globalDoc != nil {
		gTrusted, err := globalDoc.ExtractTrustedWorkspaces()
		if err != nil {
			return err
		}
		gSet = toSet(gTrusted)
	}
	var out []string
	for _, p := range generated.TrustedWorkspaces {
		if !untrustedSet[p] && !gSet[p] {
			out = append(out, p)
		}
	}
	doc.SetTrustedWorkspaces(out)
	return nil
}

func toSet(items []string) map[string]bool {
	s := make(map[string]bool, len(items))
	for _, item := range items {
		s[item] = true
	}
	return s
}

func filterOut(items []string, drop map[string]bool) []string {
	if len(drop) == 0 {
		return items
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		if !drop[item] {
			out = append(out, item)
		}
	}
	return out
}

func mergeSlices(existing, additions []string) []string {
	seen := toSet(existing)
	out := make([]string, len(existing), len(existing)+len(additions))
	copy(out, existing)
	for _, a := range additions {
		if !seen[a] {
			seen[a] = true
			out = append(out, a)
		}
	}
	return out
}
