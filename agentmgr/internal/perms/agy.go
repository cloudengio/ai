// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package perms

import (
	"fmt"
	"io"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"cloudeng.io/cmdutil/permissions"
)

// TranslateAgy converts an IR into Antigravity CLI (agy) permissions rules.
func TranslateAgy(ir *IR, policy UnsupportedPolicy, warnOut io.Writer) (*AgentPermissions, error) {
	out := &AgentPermissions{}
	diags := slices.Clone(ir.Diagnostics)

	for _, c := range ir.Commands {
		rule, err := matchToAgyCommand(c.Match, c.Mode)
		if err != nil {
			diags = append(diags, Diagnostic{Source: c.Name, Expr: c.Match.Raw, Reason: err.Error()})
			continue
		}
		out.add(c.Mode, rule)
	}
	diags = append(diags, translateAgyFiles(ir.Files, out)...)
	diags = append(diags, translateAgyNets(ir.Nets, out)...)
	for _, m := range ir.MCP {
		if m.Server == "*" && m.Tool == "*" {
			out.add(m.Mode, "mcp(*)")
			continue
		}
		out.add(m.Mode, fmt.Sprintf("mcp(%s/%s)", m.Server, m.Tool))
	}

	if len(ir.WebSearch) > 0 {
		diags = append(diags, Diagnostic{
			Source: "web_search",
			Reason: "web_search is only supported for Claude Code",
		})
	}
	for _, b := range ir.BrowserRules {
		target, err := agyURLTarget(b.Target, b.Mode)
		if err != nil {
			diags = append(diags, Diagnostic{Source: b.Kind, Expr: b.Target, Reason: err.Error()})
			continue
		}
		out.add(b.Mode, fmt.Sprintf("%s(%s)", b.Kind, target))
	}

	if err := translateTrustedWorkspaces(ir.Trusted, out); err != nil {
		return nil, err
	}
	out.Sandbox = ir.Sandbox.Agy.settings()

	if err := reportDiagnostics(diags, policy, warnOut); err != nil {
		return nil, err
	}
	out.finalize()
	return out, nil
}

// agyURLTarget returns the agy form of a domain rule or URL prefix. agy
// matches hostnames, including their subdomains, and ignores URL paths. Hence
// the leading "*." or "." of a domain rule is removed and a URL prefix is
// replaced by its host, which is only done for deny and ask rules since for an
// allow rule it would allow every path.
func agyURLTarget(target string, mode RuleMode) (string, error) {
	if target == "*" {
		return target, nil
	}
	if !strings.Contains(target, "://") {
		return strings.TrimPrefix(strings.TrimPrefix(target, "*"), "."), nil
	}
	u, err := url.Parse(strings.TrimSuffix(target, "*"))
	if err != nil || u.Hostname() == "" {
		return "", fmt.Errorf("invalid URL prefix: %q", target)
	}
	if mode == ModeAllow && strings.Trim(u.Path, "/") != "" {
		return "", fmt.Errorf("agy URL rules apply to a whole domain and cannot allow only the URLs under %q", target)
	}
	return u.Hostname(), nil
}

// translateAgyFiles converts file rules. agy file rules are paths that also
// cover everything below them when they name a directory, with * as the only
// wildcard. Hence a glob of the form /dir/** is converted to /dir and other
// globs are not supported.
func translateAgyFiles(files []FileRule, out *AgentPermissions) []Diagnostic {
	var diags []Diagnostic
	for _, f := range files {
		rule, err := agyFileRule(f)
		if err != nil {
			diags = append(diags, Diagnostic{Source: f.Op + "_glob", Expr: f.Pattern, Reason: err.Error()})
			continue
		}
		out.add(f.Mode, rule)
	}
	return diags
}

func agyFileRule(f FileRule) (string, error) {
	if f.IsRegex {
		return "", fmt.Errorf("agy file rules only support globs, not regular expressions")
	}
	if f.Op == "exec" {
		return agyExecRule(f)
	}
	path := f.Pattern
	if path != "*" {
		path = strings.TrimSuffix(path, "/**")
		if path == "" {
			path = "/"
		}
		if strings.ContainsAny(path, "*?[{") {
			return "", fmt.Errorf("agy file rules cannot express the glob %q, only /dir/** or a path", f.Pattern)
		}
	}
	return fmt.Sprintf("%s_file(%s)", f.Op, path), nil
}

// agyExecRule converts a glob for the programs that can be run into a command
// rule that matches the first token of a command.
func agyExecRule(f FileRule) (string, error) {
	dir, recursive := strings.CutSuffix(f.Pattern, "/**")
	if !recursive {
		dir, _ = strings.CutSuffix(f.Pattern, "/*")
	}
	if strings.ContainsAny(dir, "*?[{") {
		return "", fmt.Errorf("agy cannot express the program glob %q, only /dir/**, /dir/* or a path", f.Pattern)
	}
	expr := regexp.QuoteMeta(dir)
	switch {
	case dir == f.Pattern:
	case recursive:
		expr += `/[^\s']+`
	default:
		expr += `/[^/\s']+`
	}
	return matchToAgyCommand(permissions.ActionMatch{Program: "^" + expr + "$"}, f.Mode)
}

func translateAgyNets(nets []NetRule, out *AgentPermissions) []Diagnostic {
	var diags []Diagnostic
	for _, n := range nets {
		switch n.Kind {
		case "domain", "url_prefix":
			target, err := agyURLTarget(n.Value, n.Mode)
			if err != nil {
				diags = append(diags, Diagnostic{Source: "network", Expr: n.Kind + ":" + n.Value, Reason: err.Error()})
				continue
			}
			out.add(n.Mode, fmt.Sprintf("read_url(%s)", target))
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
