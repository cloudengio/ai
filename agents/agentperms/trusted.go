// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package agentperms

import (
	"fmt"
	"io"
)

// MergeTrustedWorkspaces merges the generated trusted workspaces into doc's
// top-level trustedWorkspaces list, omitting any already present in globalDoc
// when it is non-nil. Workspaces negated by !trusted_workspace are handled
// according to policy: ConflictDenyWins removes them, ConflictError returns
// an error and ConflictKeep leaves existing entries as they are. An empty
// policy means ConflictDenyWins.
func MergeTrustedWorkspaces(doc, globalDoc *SettingsDoc, generated *AgentPermissions, policy ConflictPolicy, warnOut io.Writer) error {
	if len(generated.TrustedWorkspaces) == 0 && len(generated.UntrustedWorkspaces) == 0 {
		return nil
	}
	policy, err := policy.Normalize()
	if err != nil {
		return err
	}
	existing, err := doc.ExtractTrustedWorkspaces()
	if err != nil {
		return err
	}
	globalSet, err := globalTrustedSet(globalDoc)
	if err != nil {
		return err
	}
	untrustedSet := ToSet(generated.UntrustedWorkspaces)
	switch policy {
	case ConflictError:
		for _, p := range existing {
			if untrustedSet[p] {
				return fmt.Errorf("conflict: trusted workspace %q is negated by !trusted_workspace", p)
			}
		}
	case ConflictDenyWins:
		existing = filterOut(existing, untrustedSet)
	}
	var toAdd []string
	for _, p := range generated.TrustedWorkspaces {
		if untrustedSet[p] {
			if policy == ConflictError {
				return fmt.Errorf("conflict: workspace %q is both trusted and untrusted", p)
			}
			Warnf(warnOut, "warning: skipping trusted_workspace(%q) because !trusted_workspace(%q) is set\n", p, p)
			continue
		}
		if !globalSet[p] {
			toAdd = append(toAdd, p)
		}
	}
	doc.SetTrustedWorkspaces(mergeSlices(existing, toAdd))
	return nil
}

// ReplaceTrustedWorkspaces replaces doc's top-level trustedWorkspaces list with
// the generated trusted workspaces that are not negated by !trusted_workspace
// and, when globalDoc is non-nil, not already present in it. doc is unchanged
// if generated has no trusted_workspace rules.
func ReplaceTrustedWorkspaces(doc, globalDoc *SettingsDoc, generated *AgentPermissions) error {
	if len(generated.TrustedWorkspaces) == 0 && len(generated.UntrustedWorkspaces) == 0 {
		return nil
	}
	globalSet, err := globalTrustedSet(globalDoc)
	if err != nil {
		return err
	}
	untrustedSet := ToSet(generated.UntrustedWorkspaces)
	var out []string
	for _, p := range generated.TrustedWorkspaces {
		if !untrustedSet[p] && !globalSet[p] {
			out = append(out, p)
		}
	}
	doc.SetTrustedWorkspaces(out)
	return nil
}

func globalTrustedSet(globalDoc *SettingsDoc) (map[string]bool, error) {
	if globalDoc == nil {
		return nil, nil
	}
	trusted, err := globalDoc.ExtractTrustedWorkspaces()
	if err != nil {
		return nil, err
	}
	return ToSet(trusted), nil
}
