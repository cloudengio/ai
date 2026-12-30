// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

// Package agy implements agentperms.Agent for Antigravity CLI (agy).
package agy

import (
	"context"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"cloudeng.io/ai/agents/agentperms"
	"cloudeng.io/ai/agents/internal/agentimpl"
	"cloudeng.io/cmdutil/permissions"
)

// AgentName is the identifier returned by Agent.Name.
const AgentName = "agy"

// Agent implements agentperms.Agent for Antigravity CLI (agy).
type Agent struct{}

// New returns a new Antigravity CLI agentperms.Agent.
func New() Agent { return Agent{} }

// NewAgent is a cmdutil/registry factory for agentperms.Register; it
// ignores its arguments.
func NewAgent(context.Context, ...any) (agentperms.Agent, error) {
	return New(), nil
}

// Name returns AgentName ("agy").
func (Agent) Name() string { return AgentName }

// ResolvePaths returns ~/.gemini/antigravity-cli/settings.json and
// .gemini/settings.json.
func (Agent) ResolvePaths() (agentperms.ScopeTargets, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return agentperms.ScopeTargets{}, fmt.Errorf("cannot determine home directory: %w", err)
	}
	return agentperms.ScopeTargets{
		GlobalPath: filepath.Join(home, ".gemini", "antigravity-cli", "settings.json"),
		LocalPath:  agentperms.FindRepoRelative(filepath.Join(".gemini", "settings.json")),
	}, nil
}

// Merge merges generated permissions, trustedWorkspaces, and sandbox settings
// into the target scope(s).
func (Agent) Merge(targets agentperms.ScopeTargets, generated *agentperms.AgentPermissions, opts agentperms.ApplyOptions) error {
	return agentimpl.Merge(hooks, targets, generated, opts)
}

// Replace replaces managed permissions, trustedWorkspaces, and sandbox
// settings in the target scope(s).
func (Agent) Replace(targets agentperms.ScopeTargets, generated *agentperms.AgentPermissions, opts agentperms.ApplyOptions) error {
	return agentimpl.Replace(hooks, targets, generated, opts)
}

// LoadScope loads an agy settings file for display and drift analysis. agy
// has no state file and statePath is ignored.
func (Agent) LoadScope(path, statePath string) (*agentperms.ShowScopeEntry, error) {
	return agentimpl.LoadScope(hooks, path, statePath)
}

// FormatGeneratedJSON writes translated permissions in agy settings.json format.
func (Agent) FormatGeneratedJSON(w io.Writer, generated *agentperms.AgentPermissions) error {
	return agentimpl.FormatGeneratedJSON(hooks, w, generated)
}

// hooks describes how agy differs from other agents: its sandbox settings,
// and that trusted workspaces are kept in the settings file itself.
var hooks = agentimpl.Hooks{
	Sandbox: sandboxSpec,
	ApplyTrusted: func(req agentimpl.TrustRequest) ([]agentimpl.Doc, error) {
		if req.Replace {
			return nil, agentperms.ReplaceTrustedWorkspaces(req.TargetDoc, req.GlobalDoc, req.Generated)
		}
		return nil, agentperms.MergeTrustedWorkspaces(req.TargetDoc, req.GlobalDoc, req.Generated, req.Policy, req.WarnOut)
	},
	FormatTrusted: func(doc *agentperms.SettingsDoc, trusted []string) ([]*agentperms.SettingsDoc, error) {
		doc.SetTrustedWorkspaces(trusted)
		return nil, nil
	},
}

// Translate converts an IR into Antigravity CLI (agy) permissions rules.
func (Agent) Translate(ir *agentperms.IR, policy agentperms.UnsupportedPolicy, warnOut io.Writer) (*agentperms.AgentPermissions, error) {
	out := &agentperms.AgentPermissions{}
	diags := slices.Clone(ir.Diagnostics)

	for _, c := range ir.Commands {
		rule, err := matchToCommand(c.Match, c.Mode)
		if err != nil {
			diags = append(diags, agentperms.Diagnostic{Source: c.Name, Expr: c.Match.Raw, Reason: err.Error()})
			continue
		}
		out.Add(c.Mode, rule)
	}
	diags = append(diags, translateAgyFiles(ir.Files, out)...)
	diags = append(diags, translateAgyNets(ir.Nets, out)...)
	for _, m := range ir.MCP {
		if m.Server == "*" && m.Tool == "*" {
			out.Add(m.Mode, "mcp(*)")
			continue
		}
		out.Add(m.Mode, fmt.Sprintf("mcp(%s/%s)", m.Server, m.Tool))
	}

	if len(ir.WebSearch) > 0 {
		diags = append(diags, agentperms.Diagnostic{
			Source: "web_search",
			Reason: "web_search is only supported for Claude Code",
		})
	}
	for _, b := range ir.BrowserRules {
		target, err := agyURLTarget(b.Target, b.Mode)
		if err != nil {
			diags = append(diags, agentperms.Diagnostic{Source: b.Kind, Expr: b.Target, Reason: err.Error()})
			continue
		}
		out.Add(b.Mode, fmt.Sprintf("%s(%s)", b.Kind, target))
	}

	if err := agentperms.TranslateTrustedWorkspaces(ir.Trusted, out); err != nil {
		return nil, err
	}
	sbCfg, err := decodeSandbox(ir)
	if err != nil {
		return nil, err
	}
	out.Sandbox = sbCfg.settings()

	if err := agentperms.ReportDiagnostics(diags, policy, warnOut); err != nil {
		return nil, err
	}
	out.Finalize()
	return out, nil
}

func agyURLTarget(target string, mode agentperms.RuleMode) (string, error) {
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
	if mode == agentperms.ModeAllow && strings.Trim(u.Path, "/") != "" {
		return "", fmt.Errorf("agy URL rules apply to a whole domain and cannot allow only the URLs under %q", target)
	}
	return u.Hostname(), nil
}

func translateAgyFiles(files []agentperms.FileRule, out *agentperms.AgentPermissions) []agentperms.Diagnostic {
	var diags []agentperms.Diagnostic
	for _, f := range files {
		rule, err := agyFileRule(f)
		if err != nil {
			diags = append(diags, agentperms.Diagnostic{Source: f.Op + "_glob", Expr: f.Pattern, Reason: err.Error()})
			continue
		}
		out.Add(f.Mode, rule)
	}
	return diags
}

func agyFileRule(f agentperms.FileRule) (string, error) {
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

func agyExecRule(f agentperms.FileRule) (string, error) {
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
	return matchToCommand(permissions.ActionMatch{Program: "^" + expr + "$"}, f.Mode)
}

func translateAgyNets(nets []agentperms.NetRule, out *agentperms.AgentPermissions) []agentperms.Diagnostic {
	var diags []agentperms.Diagnostic
	for _, n := range nets {
		switch n.Kind {
		case "domain", "url_prefix":
			target, err := agyURLTarget(n.Value, n.Mode)
			if err != nil {
				diags = append(diags, agentperms.Diagnostic{Source: "network", Expr: n.Kind + ":" + n.Value, Reason: err.Error()})
				continue
			}
			out.Add(n.Mode, fmt.Sprintf("read_url(%s)", target))
		default:
			diags = append(diags, agentperms.Diagnostic{
				Source: "network",
				Expr:   fmt.Sprintf("%s:%s", n.Kind, n.Value),
				Reason: fmt.Sprintf("network rule kind %q is not supported by agy permissions", n.Kind),
			})
		}
	}
	return diags
}
