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

	for _, f := range ir.Files {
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

	diags = append(diags, translateClaudeNets(ir.Nets, out)...)
	for _, m := range ir.MCP {
		if strings.Contains(m.Server, "*") {
			diags = append(diags, Diagnostic{
				Source: "mcp",
				Expr:   fmt.Sprintf("%s/%s", m.Server, m.Tool),
				Reason: "Claude Code does not support wildcards in MCP server names",
			})
			continue
		}
		out.add(m.Mode, fmt.Sprintf("mcp__%s__%s", m.Server, m.Tool))
	}

	if ir.WebSearch != nil {
		out.add(*ir.WebSearch, "WebSearch")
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
	if !ir.Sandbox.Empty() {
		sb := ir.Sandbox
		out.Sandbox = &sb
	}

	if err := reportDiagnostics(diags, policy, warnOut); err != nil {
		return nil, err
	}
	out.finalize()
	return out, nil
}

func translateClaudeNets(nets []NetRule, out *AgentPermissions) []Diagnostic {
	var diags []Diagnostic
	for _, n := range nets {
		switch n.Kind {
		case "domain":
			host := strings.TrimPrefix(strings.TrimPrefix(n.Value, "*."), ".")
			out.add(n.Mode, fmt.Sprintf("WebFetch(domain:%s)", host))
		case "url_prefix":
			pat := n.Value
			if !strings.HasSuffix(pat, "*") {
				pat += "*"
			}
			out.add(n.Mode, fmt.Sprintf("WebFetch(%s)", pat))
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

func matchToClaudeBash(m permissions.ActionMatch) (string, error) {
	if m.Program != "" || m.Args != nil {
		prog, hasMeta := unescapeRegexLiterals(strings.TrimSuffix(strings.TrimPrefix(m.Program, "^"), "$"))
		if hasMeta || prog == "" {
			return "", fmt.Errorf("cannot translate program regex %q to Claude Bash glob", m.Program)
		}
		parts := []string{prog}
		for _, a := range m.Args {
			arg, meta := unescapeRegexLiterals(strings.TrimSuffix(strings.TrimPrefix(a, "^"), "$"))
			if meta {
				return "", fmt.Errorf("cannot translate arg regex %q to Claude Bash glob", a)
			}
			parts = append(parts, arg)
		}
		if m.Args == nil {
			parts = append(parts, "*")
		}
		return fmt.Sprintf("Bash(%s)", strings.Join(parts, " ")), nil
	}
	glob, err := regexToClaudeBashGlob(m.Command)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("Bash(%s)", glob), nil
}

// regexToClaudeBashGlob converts common anchored command regexes into Claude
// Bash(...) glob patterns.
func regexToClaudeBashGlob(re string) (string, error) {
	s := strings.TrimSpace(re)
	if s == "" {
		return "", fmt.Errorf("empty command match")
	}
	s = strings.TrimPrefix(s, "^")

	wildcard := false
	for _, suffix := range []string{`(\s+.*)?$`, `(\s+.*)?`, `\s+.*$`, `\s+.*`, `\b$`, `\b`} {
		if strings.HasSuffix(s, suffix) {
			s = strings.TrimSuffix(s, suffix)
			wildcard = true
			break
		}
	}
	if !wildcard && strings.HasSuffix(s, ".*$") {
		s = strings.TrimSuffix(s, ".*$")
		wildcard = true
	} else if !wildcard && strings.HasSuffix(s, ".*") {
		s = strings.TrimSuffix(s, ".*")
		wildcard = true
	}
	s = strings.TrimSuffix(s, "$")
	s = strings.ReplaceAll(s, `\s+`, " ")
	s = strings.ReplaceAll(s, `\s*`, " ")

	lit, hasMeta := unescapeRegexLiterals(s)
	if hasMeta {
		return "", fmt.Errorf("cannot losslessly translate regex %q to Claude Bash glob", re)
	}
	lit = strings.TrimSpace(lit)
	if lit == "" {
		if wildcard {
			return "*", nil
		}
		return "", fmt.Errorf("cannot translate regex %q to empty Claude Bash glob", re)
	}
	if wildcard {
		return lit + " *", nil
	}
	return lit, nil
}
