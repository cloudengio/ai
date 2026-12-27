// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package agentperms

import (
	"slices"
)

// AgentPermissions holds translated allow, ask, and deny rule strings for an agent.
type AgentPermissions struct {
	Allow               []string        `json:"allow,omitempty"`
	Ask                 []string        `json:"ask,omitempty"`
	Deny                []string        `json:"deny,omitempty"`
	TrustedWorkspaces   []string        `json:"trustedWorkspaces,omitempty"`
	UntrustedWorkspaces []string        `json:"-"`
	Sandbox             SandboxSettings `json:"sandbox,omitempty"`
}

// Add appends rule to the slice corresponding to mode.
func (p *AgentPermissions) Add(mode RuleMode, rule string) {
	if rule == "" {
		return
	}
	switch mode {
	case ModeDeny:
		p.Deny = append(p.Deny, rule)
	case ModeAsk:
		p.Ask = append(p.Ask, rule)
	default:
		p.Allow = append(p.Allow, rule)
	}
}

// Finalize deduplicates and sorts all rule lists.
func (p *AgentPermissions) Finalize() {
	p.Allow = DedupSorted(p.Allow)
	p.Ask = DedupSorted(p.Ask)
	p.Deny = DedupSorted(p.Deny)
	p.TrustedWorkspaces = DedupSorted(p.TrustedWorkspaces)
	p.UntrustedWorkspaces = DedupSorted(p.UntrustedWorkspaces)
}

// TranslateTrustedWorkspaces normalizes trusted workspace paths into out.
func TranslateTrustedWorkspaces(rules []TrustedRule, out *AgentPermissions) error {
	for _, t := range rules {
		norm, err := normalizeTrustedWorkspacePath(t.Path)
		if err != nil {
			return err
		}
		if t.Deny {
			out.UntrustedWorkspaces = append(out.UntrustedWorkspaces, norm)
		} else {
			out.TrustedWorkspaces = append(out.TrustedWorkspaces, norm)
		}
	}
	return nil
}

// DedupSorted returns a sorted, deduplicated copy of in.
func DedupSorted(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := slices.Clone(in)
	slices.Sort(out)
	return slices.Compact(out)
}
