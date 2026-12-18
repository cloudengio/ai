// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package perms

import (
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode"

	"cloudeng.io/cmdutil/permissions"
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

// CommandRule represents a command allow or deny rule.
type CommandRule struct {
	Deny  bool
	Name  string
	Match permissions.ActionMatch
}

// FileRule represents a file read, write, or exec rule.
type FileRule struct {
	Deny    bool
	Op      string // "read", "write", "exec"
	Pattern string
	IsRegex bool
}

// NetRule represents a network ACL or connection rule.
type NetRule struct {
	Deny  bool
	Kind  string // "domain", "domain_all", "url_prefix", "url_regex", "url_all", "ip", "port", "net_connect"
	Value string
}

// TrustedRule represents a trusted_workspace path rule.
type TrustedRule struct {
	Deny bool
	Path string
}

// IR is the agent-neutral intermediate representation extracted from a
// validated permissions.Config.
type IR struct {
	Commands    []CommandRule
	Files       []FileRule
	Nets        []NetRule
	Trusted     []TrustedRule
	Diagnostics []Diagnostic
}

// ExtractIR flattens a validated permissions.Config into an IR.
func ExtractIR(cfg *permissions.Config) (*IR, error) {
	ir := &IR{}
	for _, d := range cfg.Deny {
		ir.Commands = append(ir.Commands, CommandRule{
			Deny:  true,
			Name:  d.NameOrMatch(),
			Match: d.Match,
		})
	}

	applied := collectAppliedSets(cfg)
	for _, a := range cfg.Allow {
		src := a.NameOrMatch()
		ir.Commands = append(ir.Commands, CommandRule{
			Deny:  false,
			Name:  src,
			Match: a.Match,
		})
		var exprs []string
		if a.Name != "" {
			exprs = append(exprs, applied[a.Name]...)
		}
		exprs = append(exprs, applied[permissions.AllActions]...)
		exprs = append(exprs, a.Permissions...)

		if err := ir.expandExprs(cfg, src, exprs, make(map[string]bool)); err != nil {
			return nil, err
		}
	}
	return ir, nil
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

func (ir *IR) expandExprs(cfg *permissions.Config, src string, exprs []string, stack map[string]bool) error {
	for _, raw := range exprs {
		ex, err := parseExpr(raw)
		if err != nil {
			return err
		}
		if err := ir.handleExpr(cfg, src, raw, ex, stack); err != nil {
			return err
		}
	}
	return nil
}

func (ir *IR) handleExpr(cfg *permissions.Config, src, raw string, ex parsedExpr, stack map[string]bool) error {
	switch ex.name {
	case "use":
		return ir.handleUse(cfg, src, ex.args, stack)
	case permissions.FuncReadGlob, permissions.FuncWriteGlob, permissions.FuncExecGlob:
		ir.addFileRules(ex.deny, strings.TrimSuffix(ex.name, "_glob"), ex.args, false)
	case permissions.FuncReadRegex, permissions.FuncWriteRegex, permissions.FuncExecRegex:
		ir.addFileRules(ex.deny, strings.TrimSuffix(ex.name, "_regex"), ex.args, true)
	case permissions.FuncAction, "allow", "deny":
		ir.handleNestedAction(src, raw, ex)
	case permissions.FuncNetACL:
		return ir.handleNetACL(cfg, src, ex.args)
	case permissions.FuncNetConnect:
		for _, a := range ex.args {
			ir.Nets = append(ir.Nets, NetRule{Deny: ex.deny, Kind: "net_connect", Value: a})
		}
	case "trusted_workspace":
		for _, a := range ex.args {
			ir.Trusted = append(ir.Trusted, TrustedRule{Deny: ex.deny, Path: a})
		}
	default:
		ir.Diagnostics = append(ir.Diagnostics, Diagnostic{
			Source: src,
			Expr:   raw,
			Reason: fmt.Sprintf("permission function %q is not supported in agent settings", ex.name),
		})
	}
	return nil
}

func (ir *IR) handleUse(cfg *permissions.Config, src string, args []string, stack map[string]bool) error {
	for _, setName := range args {
		if stack[setName] {
			return fmt.Errorf("cyclic use(%q) in %s", setName, src)
		}
		stack[setName] = true
		err := ir.expandExprs(cfg, src, cfg.Permissions[setName], stack)
		delete(stack, setName)
		if err != nil {
			return err
		}
	}
	return nil
}

func (ir *IR) addFileRules(deny bool, op string, args []string, isRegex bool) {
	for _, a := range args {
		ir.Files = append(ir.Files, FileRule{Deny: deny, Op: op, Pattern: a, IsRegex: isRegex})
	}
}

func (ir *IR) handleNestedAction(src, raw string, ex parsedExpr) {
	deny := ex.deny
	if ex.name == "deny" {
		deny = !deny
	}
	ir.Diagnostics = append(ir.Diagnostics, Diagnostic{
		Source: src,
		Expr:   raw,
		Reason: "nested action rule flattened to global scope",
	})
	for _, a := range ex.args {
		ir.Commands = append(ir.Commands, CommandRule{
			Deny:  deny,
			Name:  src,
			Match: permissions.ActionMatch{Command: a, Raw: a},
		})
	}
}

func (ir *IR) handleNetACL(cfg *permissions.Config, src string, args []string) error {
	for _, name := range args {
		acl, ok := cfg.Network[name]
		if !ok {
			return fmt.Errorf("unknown network ACL %q in %s", name, src)
		}
		ir.addNetworkACL(acl)
	}
	return nil
}

func (ir *IR) addNetworkACL(acl permissions.NetworkACLConfig) {
	for _, d := range acl.Domains.Deny {
		ir.Nets = append(ir.Nets, NetRule{Deny: true, Kind: "domain", Value: d})
	}
	for _, d := range acl.Domains.Allow {
		ir.Nets = append(ir.Nets, NetRule{Deny: false, Kind: "domain", Value: d})
	}
	if acl.Domains.AllowAll {
		ir.Nets = append(ir.Nets, NetRule{Deny: false, Kind: "domain_all", Value: "*"})
	}
	for _, u := range acl.URLs.DenyPrefixes {
		ir.Nets = append(ir.Nets, NetRule{Deny: true, Kind: "url_prefix", Value: u})
	}
	for _, u := range acl.URLs.AllowPrefixes {
		ir.Nets = append(ir.Nets, NetRule{Deny: false, Kind: "url_prefix", Value: u})
	}
	for _, u := range acl.URLs.DenyRegexps {
		ir.Nets = append(ir.Nets, NetRule{Deny: true, Kind: "url_regex", Value: u})
	}
	for _, u := range acl.URLs.AllowRegexps {
		ir.Nets = append(ir.Nets, NetRule{Deny: false, Kind: "url_regex", Value: u})
	}
	if acl.URLs.AllowAll {
		ir.Nets = append(ir.Nets, NetRule{Deny: false, Kind: "url_all", Value: "*"})
	}
	for _, ip := range acl.IPs.Deny {
		ir.Nets = append(ir.Nets, NetRule{Deny: true, Kind: "ip", Value: ip})
	}
	for _, ip := range acl.IPs.Allow {
		ir.Nets = append(ir.Nets, NetRule{Deny: false, Kind: "ip", Value: ip})
	}
	for _, p := range acl.Ports.Deny {
		ir.Nets = append(ir.Nets, NetRule{Deny: true, Kind: "port", Value: fmt.Sprintf("%d", p)})
	}
	for _, p := range acl.Ports.Allow {
		ir.Nets = append(ir.Nets, NetRule{Deny: false, Kind: "port", Value: fmt.Sprintf("%d", p)})
	}
}

func reportDiagnostics(diags []Diagnostic, policy UnsupportedPolicy, warnOut io.Writer) error {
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
