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
		out.add(c.Deny, matchToAgyCommand(c.Match))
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
			out.add(f.Deny, fmt.Sprintf("read_file(%s)", f.Pattern))
		case "write":
			out.add(f.Deny, fmt.Sprintf("write_file(%s)", f.Pattern))
		case "exec":
			out.add(f.Deny, fmt.Sprintf("command(%s)", f.Pattern))
		}
	}

	for _, n := range ir.Nets {
		switch n.Kind {
		case "domain":
			host := strings.TrimPrefix(strings.TrimPrefix(n.Value, "*."), ".")
			out.add(n.Deny, fmt.Sprintf("read_url(domain:%s)", host))
		case "url_prefix":
			pat := n.Value
			if !strings.HasSuffix(pat, "*") {
				pat += "*"
			}
			out.add(n.Deny, fmt.Sprintf("read_url(%s)", pat))
		default:
			diags = append(diags, Diagnostic{
				Source: "network",
				Expr:   fmt.Sprintf("%s:%s", n.Kind, n.Value),
				Reason: fmt.Sprintf("network rule kind %q is not supported by agy permissions", n.Kind),
			})
		}
	}

	if err := translateTrustedWorkspaces(ir.Trusted, out); err != nil {
		return nil, err
	}

	if err := reportDiagnostics(diags, policy, warnOut); err != nil {
		return nil, err
	}
	out.finalize()
	return out, nil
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
