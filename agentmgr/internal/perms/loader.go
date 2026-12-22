// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package perms

import (
	"context"
	"fmt"
	"os"
	"path"
	"regexp"
	"strings"

	"cloudeng.io/cmdutil/cmdyaml"
	"cloudeng.io/cmdutil/permissions"
	"cloudeng.io/file/localfs"
)

// RuleLists defines allow, ask, and deny entries.
type RuleLists struct {
	Allow []string `yaml:"allow,omitempty" json:"allow,omitempty"`
	Ask   []string `yaml:"ask,omitempty" json:"ask,omitempty"`
	Deny  []string `yaml:"deny,omitempty" json:"deny,omitempty"`
}

// forEach calls fn for every entry, stopping at the first error.
func (r RuleLists) forEach(fn func(mode RuleMode, item string) error) error {
	for _, l := range []struct {
		mode  RuleMode
		items []string
	}{
		{ModeDeny, r.Deny},
		{ModeAsk, r.Ask},
		{ModeAllow, r.Allow},
	} {
		for _, item := range l.items {
			if err := fn(l.mode, item); err != nil {
				return err
			}
		}
	}
	return nil
}

// WebConfig defines Claude WebSearch and agy browser subagent URL rules.
type WebConfig struct {
	Search      string    `yaml:"search,omitempty" json:"search,omitempty"`
	ExecuteURL  RuleLists `yaml:"execute_url,omitempty" json:"execute_url,omitempty"`
	DownloadURL RuleLists `yaml:"download_url,omitempty" json:"download_url,omitempty"`
}

// Config extends permissions.Config with ask, mcp, web, and sandbox blocks.
type Config struct {
	permissions.Config `yaml:",inline"`
	Ask                []permissions.ActionSpec `yaml:"ask,omitempty" json:"ask,omitempty"`
	MCP                RuleLists                `yaml:"mcp,omitempty" json:"mcp,omitempty"`
	Web                WebConfig                `yaml:"web,omitempty" json:"web,omitempty"`
	Sandbox            SandboxConfig            `yaml:"sandbox,omitempty" json:"sandbox,omitempty"`
}

// LoadOptions configures YAML loading and variable expansion.
type LoadOptions struct {
	ExpandEnv   bool
	Vars        map[string]string
	ListVars    map[string][]string
	BuiltinYAML []byte
}

type builtinFS struct {
	*localfs.T
	name string
	data []byte
}

func (b *builtinFS) ReadFileCtx(ctx context.Context, name string) ([]byte, error) {
	if name == b.name {
		return b.data, nil
	}
	return b.T.ReadFileCtx(ctx, name)
}

// Load parses one or more cmdutil/permissions YAML files (plus optional ask
// blocks) and validates them via Config.Compile.
func Load(ctx context.Context, files []string, opts LoadOptions) (*Config, error) {
	yamlOpts := []cmdyaml.Option{
		cmdyaml.WithYAMLVariables("variables"),
		cmdyaml.WithAppendSequences(),
	}
	if len(opts.BuiltinYAML) > 0 {
		const builtinName = "<builtin>" // cannot be confused with a file argument
		yamlOpts = append(yamlOpts, cmdyaml.WithFS(&builtinFS{
			T:    localfs.New(),
			name: builtinName,
			data: opts.BuiltinYAML,
		}))
		files = append([]string{builtinName}, files...)
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("at least one YAML file is required")
	}
	if opts.ExpandEnv || len(opts.Vars) > 0 || len(opts.ListVars) > 0 {
		yamlOpts = append(yamlOpts, cmdyaml.WithExpandMapping(func(k string) string {
			if v, ok := opts.Vars[k]; ok {
				return v
			}
			if vals, ok := opts.ListVars[k]; ok {
				return formatListArgs(vals)
			}
			if opts.ExpandEnv {
				if v, ok := os.LookupEnv(k); ok {
					return v
				}
			}
			return ""
		}))
	}
	var cfg Config
	p := cmdyaml.NewParser(append([]cmdyaml.Option{cmdyaml.WithStrictFields(true)}, yamlOpts...)...)
	if err := p.ParseFiles(ctx, &cfg, files...); err != nil {
		return nil, err
	}
	if err := validateConfig(ctx, &cfg); err != nil {
		return nil, err
	}
	return &cfg, nil
}

func validateConfig(ctx context.Context, cfg *Config) error {
	regs := []*permissions.Registry{permissions.DefaultRegistry(), validationRegistry(), permissions.AccessFuncs()}
	if _, err := cfg.Compile(ctx, regs...); err != nil {
		return err
	}
	if len(cfg.Ask) > 0 {
		askCfg := permissions.Config{
			Permissions: cfg.Permissions,
			Network:     cfg.Network,
			Allow:       cfg.Ask,
		}
		if _, err := askCfg.Compile(ctx, regs...); err != nil {
			return fmt.Errorf("ask: %w", err)
		}
	}
	if err := validateMCPConfig(cfg.MCP); err != nil {
		return err
	}
	if err := validateWebConfig(cfg.Web); err != nil {
		return err
	}
	return validateSandboxConfig(cfg.Sandbox)
}

func formatListArgs(vals []string) string {
	quoted := make([]string, len(vals))
	for i, v := range vals {
		escaped := strings.ReplaceAll(v, `\`, `\\`)
		escaped = strings.ReplaceAll(escaped, `'`, `\'`)
		quoted[i] = "'" + escaped + "'"
	}
	return strings.Join(quoted, ", ")
}

type noopPerm struct {
	kind string
}

func (p *noopPerm) Kind() string           { return p.kind }
func (p *noopPerm) Args(_ ...string) error { return nil }

type actionValidatePerm struct{}

func (*actionValidatePerm) Kind() string { return permissions.KindAction }
func (*actionValidatePerm) Args(args ...string) error {
	if len(args) == 0 {
		return fmt.Errorf("action: requires at least one pattern")
	}
	for _, a := range args {
		if a == "" {
			return fmt.Errorf("action: empty pattern")
		}
		if _, err := regexp.Compile(a); err != nil {
			return fmt.Errorf("action: invalid regex %q: %w", a, err)
		}
	}
	return nil
}

func validationRegistry() *permissions.Registry {
	reg := &permissions.Registry{}
	permissions.Register(reg, permissions.FuncAction, func(context.Context, ...any) (*actionValidatePerm, error) {
		return &actionValidatePerm{}, nil
	})
	permissions.Register(reg, permissions.FuncSignal, func(context.Context, ...any) (*noopPerm, error) {
		return &noopPerm{kind: permissions.KindSignal}, nil
	})
	permissions.Register(reg, "trusted_workspace", func(context.Context, ...any) (*trustedWorkspacePerm, error) {
		return &trustedWorkspacePerm{}, nil
	})
	permissions.Register(reg, "mcp", func(context.Context, ...any) (*mcpPerm, error) {
		return &mcpPerm{}, nil
	})
	permissions.Register(reg, "web_search", func(context.Context, ...any) (*webSearchPerm, error) {
		return &webSearchPerm{}, nil
	})
	permissions.Register(reg, "execute_url", func(context.Context, ...any) (*browserURLPerm, error) {
		return &browserURLPerm{fn: "execute_url"}, nil
	})
	permissions.Register(reg, "download_url", func(context.Context, ...any) (*browserURLPerm, error) {
		return &browserURLPerm{fn: "download_url"}, nil
	})
	return reg
}

type webSearchPerm struct{}

func (*webSearchPerm) Kind() string { return "web-search" }
func (*webSearchPerm) Args(args ...string) error {
	if len(args) != 0 {
		return fmt.Errorf("web_search: takes no arguments")
	}
	return nil
}

type browserURLPerm struct {
	fn string
}

func (p *browserURLPerm) Kind() string { return p.fn }
func (p *browserURLPerm) Args(args ...string) error {
	if len(args) == 0 {
		return fmt.Errorf("%s: requires at least one domain or URL prefix", p.fn)
	}
	for _, a := range args {
		if err := validateBrowserTarget(a); err != nil {
			return fmt.Errorf("%s: %w", p.fn, err)
		}
	}
	return nil
}

// validateBrowserTarget accepts "*", a domain rule or an absolute URL prefix that
// cannot match any other host.
func validateBrowserTarget(raw string) error {
	t := strings.TrimSpace(raw)
	switch {
	case t == "*":
		return nil
	case strings.Contains(t, "://"):
		return permissions.URLACLConfig{AllowPrefixes: []string{t}}.Validate()
	default:
		return permissions.DomainACLConfig{Allow: []string{t}}.Validate()
	}
}

// browserACL is the configuration for one of agy's browser permissions.
type browserACL struct {
	kind  string
	rules RuleLists
}

func (c WebConfig) browserACLs() []browserACL {
	return []browserACL{
		{"execute_url", c.ExecuteURL},
		{"download_url", c.DownloadURL},
	}
}

func validateWebConfig(cfg WebConfig) error {
	if cfg.Search != "" {
		if _, err := parseRuleMode(cfg.Search); err != nil {
			return fmt.Errorf("web.search: %w", err)
		}
	}
	for _, acl := range cfg.browserACLs() {
		err := acl.rules.forEach(func(_ RuleMode, item string) error {
			return validateBrowserTarget(item)
		})
		if err != nil {
			return fmt.Errorf("web.%s: %w", acl.kind, err)
		}
	}
	return nil
}

type mcpPerm struct{}

func (*mcpPerm) Kind() string { return "mcp" }
func (*mcpPerm) Args(args ...string) error {
	if len(args) == 0 {
		return fmt.Errorf("mcp: requires at least one server/tool pattern")
	}
	for _, a := range args {
		if _, _, err := parseMCPSpec(a); err != nil {
			return err
		}
	}
	return nil
}

func validateMCPConfig(cfg RuleLists) error {
	return cfg.forEach(func(_ RuleMode, item string) error {
		_, _, err := parseMCPSpec(item)
		return err
	})
}

func parseMCPSpec(raw string) (server, tool string, err error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", "", fmt.Errorf("mcp: empty server/tool specification")
	}
	if s == "*" || s == "*/*" {
		return "*", "*", nil
	}
	srv, tl, hasSlash := strings.Cut(s, "/")
	if !hasSlash {
		return s, "*", nil
	}
	srv, tl = strings.TrimSpace(srv), strings.TrimSpace(tl)
	if srv == "" || tl == "" || strings.Contains(tl, "/") {
		return "", "", fmt.Errorf("mcp: invalid server/tool specification %q", raw)
	}
	return srv, tl, nil
}

type trustedWorkspacePerm struct{}

func (*trustedWorkspacePerm) Kind() string { return "trusted-workspace" }
func (*trustedWorkspacePerm) Args(args ...string) error {
	if len(args) == 0 {
		return fmt.Errorf("trusted_workspace: requires at least one workspace path")
	}
	for _, a := range args {
		if _, err := normalizeTrustedWorkspacePath(a); err != nil {
			return err
		}
	}
	return nil
}

func normalizeTrustedWorkspacePath(raw string) (string, error) {
	if raw == "" {
		return "", fmt.Errorf("trusted_workspace: empty workspace path")
	}
	s := strings.TrimSuffix(raw, "/**")
	if s == "" {
		s = "/"
	}
	if !path.IsAbs(s) {
		return "", fmt.Errorf("trusted_workspace: workspace path %q must be absolute", raw)
	}
	if strings.ContainsAny(s, "*?[") {
		return "", fmt.Errorf("trusted_workspace: wildcards are not supported in workspace path %q", raw)
	}
	return path.Clean(s), nil
}
