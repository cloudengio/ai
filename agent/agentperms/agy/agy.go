// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

// Package agy implements agentperms.Agent for Antigravity CLI (agy).
package agy

import (
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"cloudeng.io/ai/agent/agentperms"
	"cloudeng.io/cmdutil/permissions"
)

func init() {
	agentperms.Register(New())
}

// Agent implements agentperms.Agent for Antigravity CLI (agy).
type Agent struct{}

// New returns a new Antigravity CLI agentperms.Agent.
func New() Agent { return Agent{} }

// Name returns "agy".
func (Agent) Name() string { return "agy" }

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

// Translate converts ir into Antigravity CLI permissions rules.
func (Agent) Translate(ir *agentperms.IR, policy agentperms.UnsupportedPolicy, warnOut io.Writer) (*agentperms.AgentPermissions, error) {
	return Translate(ir, policy, warnOut)
}

// Merge merges generated permissions, trustedWorkspaces, and sandbox settings
// into the target scope(s).
func (Agent) Merge(targets agentperms.ScopeTargets, generated *agentperms.AgentPermissions, opts agentperms.ApplyOptions) error {
	target, targetDoc, globalDoc, err := agentperms.ResolveWriteDocs(opts.GlobalOnly, opts.LocalOnly, targets.GlobalPath, targets.LocalPath)
	if err != nil {
		return err
	}
	if err := agentperms.MergeWithGlobal(targetDoc, globalDoc, generated, opts.ConflictPolicy, opts.WarnOut); err != nil {
		return err
	}
	if err := mergeTrusted(targetDoc, globalDoc, generated, opts.ConflictPolicy, opts.WarnOut); err != nil {
		return err
	}
	if err := agentperms.ApplySandbox(targetDoc, globalDoc, sandboxSpec, generated, false, opts.ConflictPolicy, opts.WarnOut); err != nil {
		return err
	}
	return agentperms.WriteOrPrint(targetDoc, target, opts.DryRun, opts.Backup, opts.Stdout)
}

// Replace replaces managed permissions, trustedWorkspaces, and sandbox
// settings in the target scope(s).
func (Agent) Replace(targets agentperms.ScopeTargets, generated *agentperms.AgentPermissions, opts agentperms.ApplyOptions) error {
	target, targetDoc, globalDoc, err := agentperms.ResolveWriteDocs(opts.GlobalOnly, opts.LocalOnly, targets.GlobalPath, targets.LocalPath)
	if err != nil {
		return err
	}
	if err := agentperms.ReplaceWithGlobal(targetDoc, globalDoc, generated, opts.ClearAsk, opts.WarnOut); err != nil {
		return err
	}
	if err := replaceTrusted(targetDoc, globalDoc, generated); err != nil {
		return err
	}
	if err := agentperms.ApplySandbox(targetDoc, globalDoc, sandboxSpec, generated, true, agentperms.ConflictDenyWins, opts.WarnOut); err != nil {
		return err
	}
	return agentperms.WriteOrPrint(targetDoc, target, opts.DryRun, opts.Backup, opts.Stdout)
}

// LoadScope loads an agy settings file for display and drift analysis.
func (Agent) LoadScope(path, _ string) (*agentperms.ShowScopeEntry, error) {
	return agentperms.LoadShowScope(path, sandboxSpec)
}

// Analyze compares installed agy scopes against generated permissions.
func (Agent) Analyze(global, local *agentperms.ShowScopeEntry, generated *agentperms.AgentPermissions) *agentperms.AnalyzeResult {
	return agentperms.AnalyzeScopes(global, local, generated)
}

// FormatGeneratedText writes translated permissions in human-readable form.
func (Agent) FormatGeneratedText(w io.Writer, generated *agentperms.AgentPermissions) error {
	return agentperms.FormatGeneratedText(w, generated)
}

// FormatGeneratedJSON writes translated permissions in agy settings.json format.
func (Agent) FormatGeneratedJSON(w io.Writer, generated *agentperms.AgentPermissions) error {
	doc, err := agentperms.BuildGeneratedDoc(sandboxSpec, generated)
	if err != nil {
		return err
	}
	if len(generated.TrustedWorkspaces) > 0 {
		doc.SetTrustedWorkspaces(generated.TrustedWorkspaces)
	}
	return agentperms.FormatGeneratedJSONDocs(w, doc)
}

// Translate converts an IR into Antigravity CLI (agy) permissions rules.
func Translate(ir *agentperms.IR, policy agentperms.UnsupportedPolicy, warnOut io.Writer) (*agentperms.AgentPermissions, error) {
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
