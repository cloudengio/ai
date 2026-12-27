// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package agentperms

import (
	"bytes"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode"

	"cloudeng.io/cmdutil/permissions"
	"gopkg.in/yaml.v3"
)

// UnsupportedPolicy controls how untranslatable cmdutil/permissions rules are handled.
type UnsupportedPolicy string

const (
	UnsupportedError  UnsupportedPolicy = "error"
	UnsupportedWarn   UnsupportedPolicy = "warn"
	UnsupportedIgnore UnsupportedPolicy = "ignore"
)

// ParseUnsupportedPolicy parses a string into an UnsupportedPolicy.
func ParseUnsupportedPolicy(s string) (UnsupportedPolicy, error) {
	switch UnsupportedPolicy(s) {
	case UnsupportedError, UnsupportedWarn, UnsupportedIgnore:
		return UnsupportedPolicy(s), nil
	default:
		return "", fmt.Errorf("invalid unsupported policy %q: expected error, warn, or ignore", s)
	}
}

// Diagnostic records a warning or error for a rule that cannot be represented
// directly in an agent's permissions format.
type Diagnostic struct {
	Source string
	Expr   string
	Reason string
}

func (d Diagnostic) String() string {
	if d.Expr != "" {
		return fmt.Sprintf("%s (%s): %s", d.Source, d.Expr, d.Reason)
	}
	return fmt.Sprintf("%s: %s", d.Source, d.Reason)
}

// RuleMode identifies whether a rule belongs to allow, ask, or deny.
type RuleMode int

const (
	ModeAllow RuleMode = iota
	ModeAsk
	ModeDeny
)

func parseRuleMode(s string) (RuleMode, error) {
	switch s {
	case "allow":
		return ModeAllow, nil
	case "ask":
		return ModeAsk, nil
	case "deny":
		return ModeDeny, nil
	}
	return ModeAllow, fmt.Errorf("invalid value %q: expected allow, ask, or deny", s)
}

// CommandRule represents a command allow, ask, or deny rule.
type CommandRule struct {
	Mode  RuleMode
	Name  string
	Match permissions.ActionMatch
}

// FileRule represents a file read, write, or exec rule.
type FileRule struct {
	Mode    RuleMode
	Op      string // "read", "write", "exec"
	Pattern string
	IsRegex bool
}

// NetRule represents a network ACL or connection rule.
type NetRule struct {
	Mode  RuleMode
	Kind  string // "domain", "domain_all", "url_prefix", "url_regex", "url_all", "ip", "port", "net_connect"
	Value string
}

// TrustedRule represents a trusted_workspace path rule.
type TrustedRule struct {
	Deny bool
	Path string
}

// MCPRule represents an MCP server/tool allow, ask, or deny rule.
type MCPRule struct {
	Mode   RuleMode
	Server string
	Tool   string
}

// BrowserRule represents a browser execute_url or download_url rule.
type BrowserRule struct {
	Mode   RuleMode
	Kind   string // "execute_url" or "download_url"
	Target string
}

// IR is the agent-neutral intermediate representation extracted from a
// validated permissions.Config.
type IR struct {
	Commands     []CommandRule
	Files        []FileRule
	Nets         []NetRule
	Trusted      []TrustedRule
	MCP          []MCPRule
	WebSearch    []RuleMode
	BrowserRules []BrowserRule
	Sandbox      map[string]yaml.Node
	Diagnostics  []Diagnostic
}

// DecodeSandbox decodes the raw YAML node for agent's sandbox configuration
// into dst using strict field checking. It returns (false, nil) if no sandbox
// section is configured for agent.
func (ir *IR) DecodeSandbox(agent string, dst any) (bool, error) {
	node, ok := ir.Sandbox[agent]
	if !ok || node.Kind == 0 {
		return false, nil
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	if err := enc.Encode(&node); err != nil {
		return false, fmt.Errorf("sandbox.%s: %w", agent, err)
	}
	if err := enc.Close(); err != nil {
		return false, fmt.Errorf("sandbox.%s: %w", agent, err)
	}
	dec := yaml.NewDecoder(&buf)
	dec.KnownFields(true)
	if err := dec.Decode(dst); err != nil {
		return false, fmt.Errorf("sandbox.%s: %w", agent, err)
	}
	return true, nil
}

// ExtractIR flattens a validated Config into an IR.
func ExtractIR(cfg *Config) (*IR, error) {
	ir := &IR{}
	for _, d := range cfg.Deny {
		ir.Commands = append(ir.Commands, CommandRule{
			Mode:  ModeDeny,
			Name:  d.NameOrMatch(),
			Match: d.Match,
		})
	}

	applied := collectAppliedSets(&cfg.Config)
	if err := ir.extractActionList(&cfg.Config, cfg.Ask, ModeAsk, nil); err != nil {
		return nil, err
	}
	if err := ir.extractActionList(&cfg.Config, cfg.Allow, ModeAllow, applied); err != nil {
		return nil, err
	}
	if err := cfg.MCP.forEach(ir.addMCPRule); err != nil {
		return nil, err
	}
	if err := ir.extractWebConfig(cfg.Web); err != nil {
		return nil, err
	}
	ir.Sandbox = cfg.Sandbox
	return ir, nil
}

func (ir *IR) extractWebConfig(cfg WebConfig) error {
	if cfg.Search != "" {
		mode, err := parseRuleMode(cfg.Search)
		if err != nil {
			return fmt.Errorf("web.search: %w", err)
		}
		ir.WebSearch = append(ir.WebSearch, mode)
	}
	for _, acl := range cfg.browserACLs() {
		err := acl.rules.forEach(func(mode RuleMode, item string) error {
			ir.addBrowserRules(mode, acl.kind, item)
			return nil
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func (ir *IR) addBrowserRules(mode RuleMode, kind string, targets ...string) {
	for _, t := range targets {
		ir.BrowserRules = append(ir.BrowserRules, BrowserRule{Mode: mode, Kind: kind, Target: strings.TrimSpace(t)})
	}
}

func (ir *IR) addMCPRule(mode RuleMode, spec string) error {
	srv, tl, err := parseMCPSpec(spec)
	if err != nil {
		return err
	}
	ir.MCP = append(ir.MCP, MCPRule{Mode: mode, Server: srv, Tool: tl})
	return nil
}

// extractActionList extracts the rules for actions. applied contains the
// permission sets to be added to them; as for permissions.Config, 'all' refers
// to every allow action and hence applied is nil for ask actions.
func (ir *IR) extractActionList(cfg *permissions.Config, actions []permissions.ActionSpec, mode RuleMode, applied map[string][]string) error {
	for _, a := range actions {
		src := a.NameOrMatch()
		ir.Commands = append(ir.Commands, CommandRule{
			Mode:  mode,
			Name:  src,
			Match: a.Match,
		})
		var exprs []string
		if a.Name != "" {
			exprs = append(exprs, applied[a.Name]...)
		}
		exprs = append(exprs, applied[permissions.AllActions]...)
		exprs = append(exprs, a.Permissions...)

		if err := ir.expandExprs(cfg, src, mode, exprs, make(map[string]bool)); err != nil {
			return err
		}
	}
	return nil
}

func collectAppliedSets(cfg *permissions.Config) map[string][]string {
	out := make(map[string][]string)
	if len(cfg.ApplyPermissions) == 0 {
		return out
	}
	setNames := make([]string, 0, len(cfg.ApplyPermissions))
	for k := range cfg.ApplyPermissions {
		setNames = append(setNames, k)
	}
	slices.Sort(setNames)
	for _, setName := range setNames {
		targets := cfg.ApplyPermissions[setName]
		for _, target := range targets {
			out[target] = append(out[target], fmt.Sprintf("use(%q)", setName))
		}
	}
	return out
}

func (ir *IR) expandExprs(cfg *permissions.Config, src string, baseMode RuleMode, exprs []string, stack map[string]bool) error {
	for _, raw := range exprs {
		ex, err := parseExpr(raw)
		if err != nil {
			return err
		}
		if err := ir.handleExpr(cfg, src, baseMode, raw, ex, stack); err != nil {
			return err
		}
	}
	return nil
}

func effectiveMode(baseMode RuleMode, negate bool) RuleMode {
	if negate {
		return ModeDeny
	}
	return baseMode
}

func (ir *IR) handleExpr(cfg *permissions.Config, src string, baseMode RuleMode, raw string, ex parsedExpr, stack map[string]bool) error {
	switch ex.name {
	case "use":
		return ir.handleUse(cfg, src, baseMode, ex.args, stack)
	case permissions.FuncReadGlob, permissions.FuncWriteGlob, permissions.FuncExecGlob:
		ir.addFileRules(effectiveMode(baseMode, ex.deny), strings.TrimSuffix(ex.name, "_glob"), ex.args, false)
	case permissions.FuncReadRegex, permissions.FuncWriteRegex, permissions.FuncExecRegex:
		ir.addFileRules(effectiveMode(baseMode, ex.deny), strings.TrimSuffix(ex.name, "_regex"), ex.args, true)
	case permissions.FuncAction, "allow", "deny":
		ir.handleNestedAction(src, baseMode, raw, ex)
	case permissions.FuncNetACL:
		return ir.handleNetACL(cfg, src, baseMode, ex.args)
	case permissions.FuncNetConnect:
		mode := effectiveMode(baseMode, ex.deny)
		for _, a := range ex.args {
			ir.Nets = append(ir.Nets, NetRule{Mode: mode, Kind: "net_connect", Value: a})
		}
	case "trusted_workspace":
		ir.handleTrustedWorkspace(src, baseMode, raw, ex)
	case "mcp":
		return ir.handleMCPExpr(effectiveMode(baseMode, ex.deny), ex.args)
	case "web_search":
		ir.WebSearch = append(ir.WebSearch, effectiveMode(baseMode, ex.deny))
	case "execute_url", "download_url":
		ir.addBrowserRules(effectiveMode(baseMode, ex.deny), ex.name, ex.args...)
	default:
		ir.Diagnostics = append(ir.Diagnostics, Diagnostic{
			Source: src,
			Expr:   raw,
			Reason: fmt.Sprintf("permission function %q is not supported in agent settings", ex.name),
		})
	}
	return nil
}

func (ir *IR) handleTrustedWorkspace(src string, baseMode RuleMode, raw string, ex parsedExpr) {
	if baseMode == ModeAsk && !ex.deny {
		ir.Diagnostics = append(ir.Diagnostics, Diagnostic{
			Source: src,
			Expr:   raw,
			Reason: "trusted_workspace cannot be used in an ask rule",
		})
		return
	}
	for _, a := range ex.args {
		ir.Trusted = append(ir.Trusted, TrustedRule{Deny: ex.deny, Path: a})
	}
}

func (ir *IR) handleMCPExpr(mode RuleMode, args []string) error {
	for _, a := range args {
		if err := ir.addMCPRule(mode, a); err != nil {
			return err
		}
	}
	return nil
}

func (ir *IR) handleUse(cfg *permissions.Config, src string, baseMode RuleMode, args []string, stack map[string]bool) error {
	for _, setName := range args {
		if stack[setName] {
			return fmt.Errorf("cyclic use(%q) in %s", setName, src)
		}
		stack[setName] = true
		err := ir.expandExprs(cfg, src, baseMode, cfg.Permissions[setName], stack)
		delete(stack, setName)
		if err != nil {
			return err
		}
	}
	return nil
}

func (ir *IR) addFileRules(mode RuleMode, op string, args []string, isRegex bool) {
	for _, a := range args {
		ir.Files = append(ir.Files, FileRule{Mode: mode, Op: op, Pattern: a, IsRegex: isRegex})
	}
}

func (ir *IR) handleNestedAction(src string, baseMode RuleMode, raw string, ex parsedExpr) {
	deny := ex.deny
	if ex.name == "deny" {
		deny = !deny
	}
	mode := effectiveMode(baseMode, deny)
	ir.Diagnostics = append(ir.Diagnostics, Diagnostic{
		Source: src,
		Expr:   raw,
		Reason: "nested action rule flattened to global scope",
	})
	for _, a := range ex.args {
		ir.Commands = append(ir.Commands, CommandRule{
			Mode:  mode,
			Name:  src,
			Match: permissions.ActionMatch{Command: a, Raw: a},
		})
	}
}

func (ir *IR) handleNetACL(cfg *permissions.Config, src string, baseMode RuleMode, args []string) error {
	for _, name := range args {
		acl, ok := cfg.Network[name]
		if !ok {
			return fmt.Errorf("unknown network ACL %q in %s", name, src)
		}
		ir.addNetworkACL(acl, baseMode)
	}
	return nil
}

func (ir *IR) addNetworkACL(acl permissions.NetworkACLConfig, baseMode RuleMode) {
	for _, d := range acl.Domains.Deny {
		ir.Nets = append(ir.Nets, NetRule{Mode: ModeDeny, Kind: "domain", Value: d})
	}
	for _, d := range acl.Domains.Allow {
		ir.Nets = append(ir.Nets, NetRule{Mode: baseMode, Kind: "domain", Value: d})
	}
	if acl.Domains.AllowAll {
		ir.Nets = append(ir.Nets, NetRule{Mode: baseMode, Kind: "domain_all", Value: "*"})
	}
	for _, u := range acl.URLs.DenyPrefixes {
		ir.Nets = append(ir.Nets, NetRule{Mode: ModeDeny, Kind: "url_prefix", Value: u})
	}
	for _, u := range acl.URLs.AllowPrefixes {
		ir.Nets = append(ir.Nets, NetRule{Mode: baseMode, Kind: "url_prefix", Value: u})
	}
	for _, u := range acl.URLs.DenyRegexps {
		ir.Nets = append(ir.Nets, NetRule{Mode: ModeDeny, Kind: "url_regex", Value: u})
	}
	for _, u := range acl.URLs.AllowRegexps {
		ir.Nets = append(ir.Nets, NetRule{Mode: baseMode, Kind: "url_regex", Value: u})
	}
	if acl.URLs.AllowAll {
		ir.Nets = append(ir.Nets, NetRule{Mode: baseMode, Kind: "url_all", Value: "*"})
	}
	for _, ip := range acl.IPs.Deny {
		ir.Nets = append(ir.Nets, NetRule{Mode: ModeDeny, Kind: "ip", Value: ip})
	}
	for _, ip := range acl.IPs.Allow {
		ir.Nets = append(ir.Nets, NetRule{Mode: baseMode, Kind: "ip", Value: ip})
	}
	for _, p := range acl.Ports.Deny {
		ir.Nets = append(ir.Nets, NetRule{Mode: ModeDeny, Kind: "port", Value: fmt.Sprintf("%d", p)})
	}
	for _, p := range acl.Ports.Allow {
		ir.Nets = append(ir.Nets, NetRule{Mode: baseMode, Kind: "port", Value: fmt.Sprintf("%d", p)})
	}
}

// ReportDiagnostics emits warnings or returns an error according to policy.
func ReportDiagnostics(diags []Diagnostic, policy UnsupportedPolicy, warnOut io.Writer) error {
	if len(diags) == 0 {
		return nil
	}
	switch policy {
	case UnsupportedIgnore:
		return nil
	case UnsupportedWarn:
		if warnOut != nil {
			for _, d := range diags {
				_, _ = fmt.Fprintf(warnOut, "warning: %s\n", d.String())
			}
		}
		return nil
	case UnsupportedError:
		msgs := make([]string, len(diags))
		for i, d := range diags {
			msgs[i] = d.String()
		}
		return fmt.Errorf("unsupported permissions:\n  %s", strings.Join(msgs, "\n  "))
	default:
		return fmt.Errorf("invalid unsupported policy %q", policy)
	}
}

type parsedExpr struct {
	deny bool
	name string
	args []string
}

func parseExpr(raw string) (parsedExpr, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return parsedExpr{}, fmt.Errorf("empty permission expression")
	}
	var deny bool
	if strings.HasPrefix(s, "!") || strings.HasPrefix(s, "~") {
		deny = true
		s = strings.TrimSpace(s[1:])
	}
	openIdx := strings.IndexByte(s, '(')
	if openIdx <= 0 || !strings.HasSuffix(s, ")") {
		return parsedExpr{}, fmt.Errorf("invalid permission expression %q", raw)
	}
	name := strings.TrimSpace(s[:openIdx])
	if err := validateFuncName(name); err != nil {
		return parsedExpr{}, err
	}
	inner := strings.TrimSpace(s[openIdx+1 : len(s)-1])
	if inner == "" {
		return parsedExpr{deny: deny, name: name}, nil
	}
	args, err := parseExprArgs(inner)
	if err != nil {
		return parsedExpr{}, fmt.Errorf("parsing arguments in %q: %w", raw, err)
	}
	return parsedExpr{deny: deny, name: name, args: args}, nil
}

func validateFuncName(name string) error {
	for i, r := range name {
		if i == 0 && !unicode.IsLetter(r) && r != '_' {
			return fmt.Errorf("invalid permission function name %q", name)
		}
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' && r != '.' {
			return fmt.Errorf("invalid permission function name %q", name)
		}
	}
	return nil
}

func parseExprArgs(s string) ([]string, error) {
	var args []string
	for i := skipSpaces(s, 0); i < len(s); i = skipSpaces(s, i) {
		var (
			arg string
			err error
		)
		if s[i] == '\'' || s[i] == '"' {
			arg, i, err = parseQuotedArg(s, i)
			if err != nil {
				return nil, err
			}
		} else {
			start := i
			for i < len(s) && s[i] != ',' {
				i++
			}
			arg = strings.TrimSpace(s[start:i])
		}
		args = append(args, arg)
		i = skipSpaces(s, i)
		if i < len(s) {
			if s[i] != ',' {
				return nil, fmt.Errorf("expected ',' got %q", s[i])
			}
			i++
		}
	}
	return args, nil
}

func skipSpaces(s string, i int) int {
	for i < len(s) && unicode.IsSpace(rune(s[i])) {
		i++
	}
	return i
}

func parseQuotedArg(s string, i int) (string, int, error) {
	quote := s[i]
	i++
	var b strings.Builder
	for i < len(s) {
		if s[i] == '\\' && i+1 < len(s) {
			next := s[i+1]
			if next == quote || next == '\\' {
				b.WriteByte(next)
				i += 2
				continue
			}
		}
		if s[i] == quote {
			return b.String(), i + 1, nil
		}
		b.WriteByte(s[i])
		i++
	}
	return "", 0, fmt.Errorf("unterminated quote")
}
