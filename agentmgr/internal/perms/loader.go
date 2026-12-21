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

// MCPConfig defines allow, ask, and deny MCP server/tool rules.
type MCPConfig struct {
	Allow []string `yaml:"allow,omitempty" json:"allow,omitempty"`
	Ask   []string `yaml:"ask,omitempty" json:"ask,omitempty"`
	Deny  []string `yaml:"deny,omitempty" json:"deny,omitempty"`
}

// WebACLConfig defines allow, ask, and deny target lists for browser URL rules.
type WebACLConfig struct {
	Allow []string `yaml:"allow,omitempty" json:"allow,omitempty"`
	Ask   []string `yaml:"ask,omitempty" json:"ask,omitempty"`
	Deny  []string `yaml:"deny,omitempty" json:"deny,omitempty"`
}

// WebConfig defines Claude WebSearch and agy browser subagent URL rules.
type WebConfig struct {
	Search      string       `yaml:"search,omitempty" json:"search,omitempty"`
	ExecuteURL  WebACLConfig `yaml:"execute_url,omitempty" json:"execute_url,omitempty"`
	DownloadURL WebACLConfig `yaml:"download_url,omitempty" json:"download_url,omitempty"`
}

// SandboxFilesystemConfig defines OS-level filesystem rules for Claude's Bash sandbox.
type SandboxFilesystemConfig struct {
	AllowRead  []string `yaml:"allow_read,omitempty" json:"allowRead,omitempty"`
	DenyRead   []string `yaml:"deny_read,omitempty" json:"denyRead,omitempty"`
	AllowWrite []string `yaml:"allow_write,omitempty" json:"allowWrite,omitempty"`
	DenyWrite  []string `yaml:"deny_write,omitempty" json:"denyWrite,omitempty"`
}

// SandboxNetworkConfig defines outbound domain rules for Claude's Bash sandbox.
type SandboxNetworkConfig struct {
	AllowedDomains []string `yaml:"allowed_domains,omitempty" json:"allowedDomains,omitempty"`
}

// SandboxConfig defines sandbox and execution mode settings for Claude and agy.
type SandboxConfig struct {
	Enabled                 *bool                   `yaml:"enabled,omitempty" json:"enabled,omitempty"`
	FailIfUnavailable       *bool                   `yaml:"fail_if_unavailable,omitempty" json:"failIfUnavailable,omitempty"`
	ToolPermission          string                  `yaml:"tool_permission,omitempty" json:"toolPermission,omitempty"`
	AgentMode               string                  `yaml:"agent_mode,omitempty" json:"agentMode,omitempty"`
	AllowNonWorkspaceAccess *bool                   `yaml:"allow_non_workspace_access,omitempty" json:"allowNonWorkspaceAccess,omitempty"`
	Filesystem              SandboxFilesystemConfig `yaml:"filesystem,omitempty" json:"filesystem,omitempty"`
	Network                 SandboxNetworkConfig    `yaml:"network,omitempty" json:"network,omitempty"`
}

// Empty reports whether no sandbox fields are set.
func (s SandboxConfig) Empty() bool {
	return s.Enabled == nil &&
		s.FailIfUnavailable == nil &&
		s.ToolPermission == "" &&
		s.AgentMode == "" &&
		s.AllowNonWorkspaceAccess == nil &&
		len(s.Filesystem.AllowRead) == 0 &&
		len(s.Filesystem.DenyRead) == 0 &&
		len(s.Filesystem.AllowWrite) == 0 &&
		len(s.Filesystem.DenyWrite) == 0 &&
		len(s.Network.AllowedDomains) == 0
}

// Config extends permissions.Config with ask, mcp, web, and sandbox blocks.
type Config struct {
	permissions.Config `yaml:",inline"`
	Ask                []permissions.ActionSpec `yaml:"ask,omitempty" json:"ask,omitempty"`
	MCP                MCPConfig                `yaml:"mcp,omitempty" json:"mcp,omitempty"`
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
		const builtinName = "builtin.yaml"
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

func validateSandboxConfig(cfg SandboxConfig) error {
	switch cfg.ToolPermission {
	case "", "request-review", "proceed-in-sandbox", "always-proceed":
	default:
		return fmt.Errorf("sandbox.tool_permission: invalid value %q: expected request-review, proceed-in-sandbox, or always-proceed", cfg.ToolPermission)
	}
	return nil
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
		if strings.TrimSpace(a) == "" {
			return fmt.Errorf("%s: empty target", p.fn)
		}
	}
	return nil
}

func validateWebConfig(cfg WebConfig) error {
	switch cfg.Search {
	case "", "allow", "ask", "deny":
	default:
		return fmt.Errorf("web.search: invalid value %q: expected allow, ask, or deny", cfg.Search)
	}
	for name, acl := range map[string]WebACLConfig{
		"web.execute_url":  cfg.ExecuteURL,
		"web.download_url": cfg.DownloadURL,
	} {
		for _, list := range [][]string{acl.Allow, acl.Ask, acl.Deny} {
			for _, item := range list {
				if strings.TrimSpace(item) == "" {
					return fmt.Errorf("%s: empty target", name)
				}
			}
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

func validateMCPConfig(cfg MCPConfig) error {
	for _, list := range [][]string{cfg.Allow, cfg.Ask, cfg.Deny} {
		for _, item := range list {
			if _, _, err := parseMCPSpec(item); err != nil {
				return fmt.Errorf("mcp: %w", err)
			}
		}
	}
	return nil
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
