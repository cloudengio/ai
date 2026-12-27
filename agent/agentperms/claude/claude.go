// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

// Package claude implements agentperms.Agent for Claude Code.
package claude

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"cloudeng.io/ai/agent/agentperms"
	"cloudeng.io/cmdutil/permissions"
)

func init() {
	agentperms.Register(New())
}

// Agent implements agentperms.Agent for Claude Code.
type Agent struct{}

// New returns a new Claude Code agentperms.Agent.
func New() Agent { return Agent{} }

// Name returns "claude".
func (Agent) Name() string { return "claude" }

// ResolvePaths returns ~/.claude/settings.json, .claude/settings.local.json,
// and ~/.claude.json.
func (Agent) ResolvePaths() (agentperms.ScopeTargets, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return agentperms.ScopeTargets{}, fmt.Errorf("cannot determine home directory: %w", err)
	}
	return agentperms.ScopeTargets{
		GlobalPath: filepath.Join(home, ".claude", "settings.json"),
		LocalPath:  agentperms.FindRepoRelative(filepath.Join(".claude", "settings.local.json")),
		StatePath:  filepath.Join(home, ".claude.json"),
	}, nil
}

// Translate converts ir into Claude Code permissions rules.
func (Agent) Translate(ir *agentperms.IR, policy agentperms.UnsupportedPolicy, warnOut io.Writer) (*agentperms.AgentPermissions, error) {
	return Translate(ir, policy, warnOut)
}

// Merge merges generated permissions into the target scope(s) and applies
// trusted workspaces to ~/.claude.json.
func (Agent) Merge(targets agentperms.ScopeTargets, generated *agentperms.AgentPermissions, opts agentperms.ApplyOptions) error {
	target, targetDoc, globalDoc, err := agentperms.ResolveWriteDocs(opts.GlobalOnly, opts.LocalOnly, targets.GlobalPath, targets.LocalPath)
	if err != nil {
		return err
	}
	if err := agentperms.MergeWithGlobal(targetDoc, globalDoc, generated, opts.ConflictPolicy, opts.WarnOut); err != nil {
		return err
	}
	if err := agentperms.ApplySandbox(targetDoc, globalDoc, sandboxSpec, generated, false, opts.ConflictPolicy, opts.WarnOut); err != nil {
		return err
	}
	if err := agentperms.WriteOrPrint(targetDoc, target, opts.DryRun, opts.Backup, opts.Stdout); err != nil {
		return err
	}
	return applyAndWriteState(targets.StatePath, generated, false, opts)
}

// Replace replaces managed permissions in the target scope(s) and updates
// trusted workspaces in ~/.claude.json.
func (Agent) Replace(targets agentperms.ScopeTargets, generated *agentperms.AgentPermissions, opts agentperms.ApplyOptions) error {
	target, targetDoc, globalDoc, err := agentperms.ResolveWriteDocs(opts.GlobalOnly, opts.LocalOnly, targets.GlobalPath, targets.LocalPath)
	if err != nil {
		return err
	}
	if err := agentperms.ReplaceWithGlobal(targetDoc, globalDoc, generated, opts.ClearAsk, opts.WarnOut); err != nil {
		return err
	}
	if err := agentperms.ApplySandbox(targetDoc, globalDoc, sandboxSpec, generated, true, agentperms.ConflictDenyWins, opts.WarnOut); err != nil {
		return err
	}
	if err := agentperms.WriteOrPrint(targetDoc, target, opts.DryRun, opts.Backup, opts.Stdout); err != nil {
		return err
	}
	return applyAndWriteState(targets.StatePath, generated, true, opts)
}

func applyAndWriteState(statePath string, generated *agentperms.AgentPermissions, replace bool, opts agentperms.ApplyOptions) error {
	if len(generated.TrustedWorkspaces) == 0 && len(generated.UntrustedWorkspaces) == 0 {
		return nil
	}
	if statePath == "" {
		t, err := New().ResolvePaths()
		if err != nil {
			return err
		}
		statePath = t.StatePath
	}
	claudeDoc, _, err := agentperms.LoadSettings(statePath)
	if err != nil {
		return err
	}
	cp := opts.ConflictPolicy
	if replace {
		cp = agentperms.ConflictDenyWins
	}
	if err := applyTrusted(claudeDoc, generated, replace, cp, opts.WarnOut); err != nil {
		return err
	}
	return agentperms.WriteOrPrint(claudeDoc, statePath, opts.DryRun, opts.Backup, opts.Stdout)
}

// LoadScope loads a Claude settings file and, when statePath is non-empty,
// merges trusted projects from ~/.claude.json into the entry.
func (Agent) LoadScope(path, statePath string) (*agentperms.ShowScopeEntry, error) {
	entry, err := agentperms.LoadShowScope(path, sandboxSpec)
	if err != nil {
		return nil, err
	}
	if statePath == "" {
		return entry, nil
	}
	claudeDoc, stateExists, err := agentperms.LoadSettings(statePath)
	if err != nil {
		return nil, err
	}
	if stateExists {
		trusted, err := extractTrustedProjects(claudeDoc)
		if err != nil {
			return nil, err
		}
		entry.TrustedWorkspaces = agentperms.DedupSorted(append(entry.TrustedWorkspaces, trusted...))
	}
	return entry, nil
}

// Analyze compares installed Claude scopes against generated permissions.
func (Agent) Analyze(global, local *agentperms.ShowScopeEntry, generated *agentperms.AgentPermissions) *agentperms.AnalyzeResult {
	return agentperms.AnalyzeScopes(global, local, generated)
}

// FormatGeneratedText writes translated permissions in human-readable form.
func (Agent) FormatGeneratedText(w io.Writer, generated *agentperms.AgentPermissions) error {
	return agentperms.FormatGeneratedText(w, generated)
}

// FormatGeneratedJSON writes translated permissions in Claude settings.json format.
func (Agent) FormatGeneratedJSON(w io.Writer, generated *agentperms.AgentPermissions) error {
	doc, err := agentperms.BuildGeneratedDoc(sandboxSpec, generated)
	if err != nil {
		return err
	}
	var extra *agentperms.SettingsDoc
	if len(generated.TrustedWorkspaces) > 0 {
		extra = agentperms.NewSettingsDoc()
		for _, p := range generated.TrustedWorkspaces {
			if err := setProjectTrust(extra, p, true); err != nil {
				return err
			}
		}
	}
	return agentperms.FormatGeneratedJSONDocs(w, doc, extra)
}

// Translate converts an IR into Claude Code permissions rules.
func Translate(ir *agentperms.IR, policy agentperms.UnsupportedPolicy, warnOut io.Writer) (*agentperms.AgentPermissions, error) {
	out := &agentperms.AgentPermissions{}
	diags := slices.Clone(ir.Diagnostics)

	for _, c := range ir.Commands {
		rule, err := matchToClaudeBash(c.Match)
		if err != nil {
			diags = append(diags, agentperms.Diagnostic{
				Source: c.Name,
				Expr:   c.Match.Raw,
				Reason: err.Error(),
			})
			continue
		}
		out.Add(c.Mode, rule)
	}

	diags = append(diags, translateClaudeFiles(ir.Files, out)...)
	diags = append(diags, translateClaudeNets(ir.Nets, out)...)
	diags = append(diags, translateClaudeMCP(ir.MCP, out)...)

	for _, mode := range ir.WebSearch {
		out.Add(mode, "WebSearch")
	}
	for _, b := range ir.BrowserRules {
		diags = append(diags, agentperms.Diagnostic{
			Source: b.Kind,
			Expr:   b.Target,
			Reason: fmt.Sprintf("%s is only supported for agy", b.Kind),
		})
	}

	if err := agentperms.TranslateTrustedWorkspaces(ir.Trusted, out); err != nil {
		return nil, err
	}
	sbCfg, err := decodeSandbox(ir)
	if err != nil {
		return nil, err
	}
	out.Sandbox = sbCfg.settings()
	if policy != agentperms.UnsupportedIgnore {
		warnSandboxWritePaths(sbCfg.Filesystem, warnOut)
	}

	if err := agentperms.ReportDiagnostics(diags, policy, warnOut); err != nil {
		return nil, err
	}
	out.Finalize()
	return out, nil
}

func translateClaudeFiles(files []agentperms.FileRule, out *agentperms.AgentPermissions) []agentperms.Diagnostic {
	var diags []agentperms.Diagnostic
	for _, f := range files {
		if f.IsRegex {
			diags = append(diags, agentperms.Diagnostic{
				Source: f.Op + "_regex",
				Expr:   f.Pattern,
				Reason: "Claude Code file rules only support globs, not regular expressions",
			})
			continue
		}
		p := claudeFilePath(f.Pattern)
		switch f.Op {
		case "read":
			out.Add(f.Mode, fmt.Sprintf("Read(%s)", p))
		case "write":
			out.Add(f.Mode, fmt.Sprintf("Edit(%s)", p))
		case "exec":
			out.Add(f.Mode, fmt.Sprintf("Bash(%s)", claudeExecPattern(f.Pattern)))
		}
	}
	return diags
}

func translateClaudeMCP(rules []agentperms.MCPRule, out *agentperms.AgentPermissions) []agentperms.Diagnostic {
	var diags []agentperms.Diagnostic
	for _, m := range rules {
		if m.Mode == agentperms.ModeAllow && strings.Contains(m.Server, "*") {
			diags = append(diags, agentperms.Diagnostic{
				Source: "mcp",
				Expr:   fmt.Sprintf("%s/%s", m.Server, m.Tool),
				Reason: "Claude Code does not support wildcards in the MCP server names of allow rules",
			})
			continue
		}
		if m.Server == "*" && m.Tool == "*" {
			out.Add(m.Mode, "mcp__*")
			continue
		}
		out.Add(m.Mode, fmt.Sprintf("mcp__%s__%s", m.Server, m.Tool))
	}
	return diags
}

func translateClaudeNets(nets []agentperms.NetRule, out *agentperms.AgentPermissions) []agentperms.Diagnostic {
	var diags []agentperms.Diagnostic
	for _, n := range nets {
		switch n.Kind {
		case "domain":
			for _, d := range claudeDomains(n.Value) {
				out.Add(n.Mode, fmt.Sprintf("WebFetch(domain:%s)", d))
			}
		default:
			diags = append(diags, agentperms.Diagnostic{
				Source: "network",
				Expr:   fmt.Sprintf("%s:%s", n.Kind, n.Value),
				Reason: fmt.Sprintf("network rule kind %q is not supported by Claude Code permissions", n.Kind),
			})
		}
	}
	return diags
}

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

func matchToClaudeBash(m permissions.ActionMatch) (string, error) {
	cmd, err := agentperms.ParseActionMatch(m)
	if err != nil {
		return "", err
	}
	words := make([]string, len(cmd.Words))
	for i, w := range cmd.Words {
		if !w.IsLit || strings.ContainsAny(w.Lit, "*") {
			return "", fmt.Errorf("cannot translate %q to a Claude Bash glob since it is not a literal", w.RE)
		}
		words[i] = w.Lit
	}
	glob := strings.Join(words, " ")
	switch {
	case cmd.Exact:
	case cmd.Partial:
		glob += "*"
	default:
		glob += " *"
	}
	return fmt.Sprintf("Bash(%s)", glob), nil
}
