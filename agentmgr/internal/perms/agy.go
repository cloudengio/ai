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

// TranslateAgy converts an IR into Antigravity CLI (agy) permissions rules.
func TranslateAgy(ir *IR, policy UnsupportedPolicy, warnOut io.Writer) (*AgentPermissions, error) {
	out := &AgentPermissions{}
	diags := slices.Clone(ir.Diagnostics)

	for _, c := range ir.Commands {
		out.add(c.Mode, matchToAgyCommand(c.Match))
	}

	for _, f := range ir.Files {
		if f.IsRegex {
			diags = append(diags, Diagnostic{
				Source: f.Op + "_regex",
				Expr:   f.Pattern,
				Reason: "agy file rules only support globs, not regular expressions",
			})
			continue
		}
		switch f.Op {
		case "read":
			out.add(f.Mode, fmt.Sprintf("read_file(%s)", f.Pattern))
		case "write":
			out.add(f.Mode, fmt.Sprintf("write_file(%s)", f.Pattern))
		case "exec":
			out.add(f.Mode, fmt.Sprintf("command(%s)", f.Pattern))
		}
	}

	diags = append(diags, translateAgyNets(ir.Nets, out)...)
	for _, m := range ir.MCP {
		if m.Server == "*" && m.Tool == "*" {
			out.add(m.Mode, "mcp(*)")
			continue
		}
		out.add(m.Mode, fmt.Sprintf("mcp(%s/%s)", m.Server, m.Tool))
	}

	if ir.WebSearch != nil {
		diags = append(diags, Diagnostic{
			Source: "web_search",
			Reason: "web_search is only supported for Claude Code",
		})
	}
	translateAgyBrowser(ir.BrowserRules, out)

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

func translateAgyBrowser(rules []BrowserRule, out *AgentPermissions) {
	for _, b := range rules {
		if strings.Contains(b.Target, "://") {
			pat := b.Target
			if !strings.HasSuffix(pat, "*") {
				pat += "*"
			}
			out.add(b.Mode, fmt.Sprintf("%s(%s)", b.Kind, pat))
			continue
		}
		host := strings.TrimPrefix(strings.TrimPrefix(b.Target, "*."), ".")
		out.add(b.Mode, fmt.Sprintf("%s(domain:%s)", b.Kind, host))
	}
}

func translateAgyNets(nets []NetRule, out *AgentPermissions) []Diagnostic {
	var diags []Diagnostic
	for _, n := range nets {
		switch n.Kind {
		case "domain":
			host := strings.TrimPrefix(strings.TrimPrefix(n.Value, "*."), ".")
			out.add(n.Mode, fmt.Sprintf("read_url(domain:%s)", host))
		case "url_prefix":
			pat := n.Value
			if !strings.HasSuffix(pat, "*") {
				pat += "*"
			}
			out.add(n.Mode, fmt.Sprintf("read_url(%s)", pat))
		default:
			diags = append(diags, Diagnostic{
				Source: "network",
				Expr:   fmt.Sprintf("%s:%s", n.Kind, n.Value),
				Reason: fmt.Sprintf("network rule kind %q is not supported by agy permissions", n.Kind),
			})
		}
	}
	return diags
}

func matchToAgyCommand(m permissions.ActionMatch) string {
	if m.Program != "" || m.Args != nil {
		prog, hasMeta := unescapeRegexLiterals(strings.TrimSuffix(strings.TrimPrefix(m.Program, "^"), "$"))
		if !hasMeta && prog != "" {
			parts := []string{prog}
			allLit := true
			for _, a := range m.Args {
				arg, meta := unescapeRegexLiterals(strings.TrimSuffix(strings.TrimPrefix(a, "^"), "$"))
				if meta {
					allLit = false
					break
				}
				parts = append(parts, arg)
			}
			if allLit {
				if m.Args == nil {
					return fmt.Sprintf("command(regex:^%s(\\s+.*)?$)", prog)
				}
				return fmt.Sprintf("command(%s)", strings.Join(parts, " "))
			}
		}
		var reParts []string
		if m.Program != "" {
			reParts = append(reParts, m.Program)
		}
		reParts = append(reParts, m.Args...)
		return fmt.Sprintf("command(regex:%s)", strings.Join(reParts, `\s+`))
	}

	s := strings.TrimSpace(m.Command)
	if strings.HasPrefix(s, "^") && strings.HasSuffix(s, "$") {
		inner := strings.TrimSuffix(strings.TrimPrefix(s, "^"), "$")
		inner = strings.ReplaceAll(inner, `\s+`, " ")
		if lit, hasMeta := unescapeRegexLiterals(inner); !hasMeta && lit != "" {
			return fmt.Sprintf("command(%s)", lit)
		}
	}
	return fmt.Sprintf("command(regex:%s)", s)
}
