// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package perms

import (
	"slices"
	"strings"
)

// AgentPermissions holds translated allow, ask, and deny rule strings for an agent.
type AgentPermissions struct {
	Allow               []string       `json:"allow,omitempty"`
	Ask                 []string       `json:"ask,omitempty"`
	Deny                []string       `json:"deny,omitempty"`
	TrustedWorkspaces   []string       `json:"trustedWorkspaces,omitempty"`
	UntrustedWorkspaces []string       `json:"-"`
	Sandbox             *SandboxConfig `json:"sandbox,omitempty"`
}

func (p *AgentPermissions) add(mode RuleMode, rule string) {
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

func (p *AgentPermissions) finalize() {
	p.Allow = dedupSorted(p.Allow)
	p.Ask = dedupSorted(p.Ask)
	p.Deny = dedupSorted(p.Deny)
	p.TrustedWorkspaces = dedupSorted(p.TrustedWorkspaces)
	p.UntrustedWorkspaces = dedupSorted(p.UntrustedWorkspaces)
}

func translateTrustedWorkspaces(rules []TrustedRule, out *AgentPermissions) error {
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

func dedupSorted(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := slices.Clone(in)
	slices.Sort(out)
	return slices.Compact(out)
}

// unescapeRegexLiterals replaces common escaped regex literal characters with
// their unescaped characters and returns whether any unescaped regex
// metacharacters remain.
func unescapeRegexLiterals(s string) (string, bool) {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			next := s[i+1]
			switch next {
			case '.', '-', '/', ':', '=', '_', '+', '?', '*', '(', ')', '[', ']', '{', '}', '|', '^', '$', '\\':
				b.WriteByte(next)
				i++
				continue
			default:
				return "", true
			}
		}
		switch s[i] {
		case '[', ']', '(', ')', '|', '+', '?', '{', '}', '^', '$':
			return "", true
		}
		b.WriteByte(s[i])
	}
	return b.String(), false
}
