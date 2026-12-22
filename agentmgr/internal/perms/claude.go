// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package perms

import (
	"fmt"
	"io"
	"slices"
	"strings"

	"cloudeng.io/cmdutil/permissions"
)

// TranslateClaude converts an IR into Claude Code permissions rules.
func TranslateClaude(ir *IR, policy UnsupportedPolicy, warnOut io.Writer) (*AgentPermissions, error) {
	out := &AgentPermissions{}
	diags := slices.Clone(ir.Diagnostics)

	for _, c := range ir.Commands {
		rule, err := matchToClaudeBash(c.Match)
		if err != nil {
			diags = append(diags, Diagnostic{
				Source: c.Name,
				Expr:   c.Match.Raw,
				Reason: err.Error(),
			})
			continue
		}
		out.add(c.Mode, rule)
	}

	diags = append(diags, translateClaudeFiles(ir.Files, out)...)
	diags = append(diags, translateClaudeNets(ir.Nets, out)...)
	diags = append(diags, translateClaudeMCP(ir.MCP, out)...)

	for _, mode := range ir.WebSearch {
		out.add(mode, "WebSearch")
	}
	for _, b := range ir.BrowserRules {
		diags = append(diags, Diagnostic{
			Source: b.Kind,
			Expr:   b.Target,
			Reason: fmt.Sprintf("%s is only supported for agy", b.Kind),
		})
	}

	if err := translateTrustedWorkspaces(ir.Trusted, out); err != nil {
		return nil, err
	}
	out.Sandbox = ir.Sandbox.Claude.settings()
	if policy != UnsupportedIgnore {
		warnSandboxWritePaths(ir.Sandbox.Claude.Filesystem, warnOut)
	}

	if err := reportDiagnostics(diags, policy, warnOut); err != nil {
		return nil, err
	}
	out.finalize()
	return out, nil
}

func translateClaudeFiles(files []FileRule, out *AgentPermissions) []Diagnostic {
	var diags []Diagnostic
	for _, f := range files {
		if f.IsRegex {
			diags = append(diags, Diagnostic{
				Source: f.Op + "_regex",
				Expr:   f.Pattern,
				Reason: "Claude Code file rules only support globs, not regular expressions",
			})
			continue
		}
		p := claudeFilePath(f.Pattern)
		switch f.Op {
		case "read":
			out.add(f.Mode, fmt.Sprintf("Read(%s)", p))
		case "write":
			out.add(f.Mode, fmt.Sprintf("Edit(%s)", p))
		case "exec":
			out.add(f.Mode, fmt.Sprintf("Bash(%s)", claudeExecPattern(f.Pattern)))
		}
	}
	return diags
}

func translateClaudeMCP(rules []MCPRule, out *AgentPermissions) []Diagnostic {
	var diags []Diagnostic
	for _, m := range rules {
		if m.Mode == ModeAllow && strings.Contains(m.Server, "*") {
			diags = append(diags, Diagnostic{
				Source: "mcp",
				Expr:   fmt.Sprintf("%s/%s", m.Server, m.Tool),
				Reason: "Claude Code does not support wildcards in the MCP server names of allow rules",
			})
			continue
		}
		if m.Server == "*" && m.Tool == "*" {
			out.add(m.Mode, "mcp__*")
			continue
		}
		out.add(m.Mode, fmt.Sprintf("mcp__%s__%s", m.Server, m.Tool))
	}
	return diags
}

func translateClaudeNets(nets []NetRule, out *AgentPermissions) []Diagnostic {
	var diags []Diagnostic
	for _, n := range nets {
		switch n.Kind {
		case "domain":
			for _, d := range claudeDomains(n.Value) {
				out.add(n.Mode, fmt.Sprintf("WebFetch(domain:%s)", d))
			}
		default:
			diags = append(diags, Diagnostic{
				Source: "network",
				Expr:   fmt.Sprintf("%s:%s", n.Kind, n.Value),
				Reason: fmt.Sprintf("network rule kind %q is not supported by Claude Code permissions", n.Kind),
			})
		}
	}
	return diags
}

// claudeDomains returns the Claude domain patterns for a domain rule. Claude
// supports exact hosts and "*.host", which matches subdomains only, so that the
// ".host" form, which matches both, requires two patterns.
func claudeDomains(d string) []string {
	if base, ok := strings.CutPrefix(d, "."); ok {
		return []string{base, "*." + base}
	}
	return []string{d}
}

func claudeFilePath(p string) string {
	if strings.HasPrefix(p, "/") && !strings.HasPrefix(p, "//") {
		return "/" + p
	}
	return p
}

func claudeExecPattern(p string) string {
	if strings.HasSuffix(p, "/**") {
		return strings.TrimSuffix(p, "**") + "*"
	}
	return p
}

// matchToClaudeBash converts a command match to a Claude Bash rule, where
// "prog args *" also matches "prog args" alone and "prog arg*" matches any
// command that starts with "prog arg".
func matchToClaudeBash(m permissions.ActionMatch) (string, error) {
	cmd, err := parseActionMatch(m)
	if err != nil {
		return "", err
	}
	words := make([]string, len(cmd.words))
	for i, w := range cmd.words {
		if !w.isLit || strings.ContainsAny(w.lit, "*") {
			return "", fmt.Errorf("cannot translate %q to a Claude Bash glob since it is not a literal", w.re)
		}
		words[i] = w.lit
	}
	glob := strings.Join(words, " ")
	switch {
	case cmd.exact:
	case cmd.partial:
		glob += "*"
	default:
		glob += " *"
	}
	return fmt.Sprintf("Bash(%s)", glob), nil
}
