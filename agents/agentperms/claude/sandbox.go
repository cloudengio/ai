// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package claude

import (
	"fmt"
	"io"
	"slices"
	"strings"

	"cloudeng.io/ai/agents/agentperms"
)

// SandboxConfig defines Claude Code's Bash sandbox settings.
type SandboxConfig struct {
	Enabled           *bool                   `yaml:"enabled,omitempty" json:"enabled,omitempty"`
	FailIfUnavailable *bool                   `yaml:"fail_if_unavailable,omitempty" json:"failIfUnavailable,omitempty"`
	Filesystem        SandboxFilesystemConfig `yaml:"filesystem,omitempty" json:"filesystem,omitempty"`
	Network           SandboxNetworkConfig    `yaml:"network,omitempty" json:"network,omitempty"`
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

const (
	sandboxEnabled        = "sandbox.enabled"
	sandboxFailIfUnavail  = "sandbox.failIfUnavailable"
	sandboxAllowRead      = "sandbox.filesystem.allowRead"
	sandboxDenyRead       = "sandbox.filesystem.denyRead"
	sandboxAllowWrite     = "sandbox.filesystem.allowWrite"
	sandboxDenyWrite      = "sandbox.filesystem.denyWrite"
	sandboxAllowedDomains = "sandbox.network.allowedDomains"
)

var sandboxSpec = agentperms.SandboxSpec{
	Keys: []string{
		sandboxEnabled, sandboxFailIfUnavail,
		sandboxAllowRead, sandboxDenyRead,
		sandboxAllowWrite, sandboxDenyWrite,
		sandboxAllowedDomains,
	},
	Scalars: map[string][]any{
		sandboxEnabled:       {true, false},
		sandboxFailIfUnavail: {true, false},
	},
}

func (c SandboxConfig) settings() agentperms.SandboxSettings {
	var out agentperms.SandboxSettings
	out = agentperms.AppendBoolSandbox(out, sandboxEnabled, c.Enabled)
	out = agentperms.AppendBoolSandbox(out, sandboxFailIfUnavail, c.FailIfUnavailable)
	empty := len(out) == 0
	for _, l := range []struct {
		key   string
		items []string
	}{
		{sandboxAllowRead, c.Filesystem.AllowRead},
		{sandboxDenyRead, c.Filesystem.DenyRead},
		{sandboxAllowWrite, c.Filesystem.AllowWrite},
		{sandboxDenyWrite, c.Filesystem.DenyWrite},
		{sandboxAllowedDomains, c.Network.AllowedDomains},
	} {
		empty = empty && len(l.items) == 0
		out = append(out, agentperms.SandboxSetting{Key: l.key, Value: agentperms.DedupSorted(l.items)})
	}
	if empty {
		return nil
	}
	return out
}

func (c SandboxConfig) validate() error {
	for _, l := range []struct {
		name  string
		paths []string
	}{
		{"allow_read", c.Filesystem.AllowRead},
		{"deny_read", c.Filesystem.DenyRead},
		{"allow_write", c.Filesystem.AllowWrite},
		{"deny_write", c.Filesystem.DenyWrite},
	} {
		for _, p := range l.paths {
			if strings.TrimSpace(p) == "" {
				return fmt.Errorf("sandbox.claude.filesystem.%s: empty path", l.name)
			}
		}
	}
	for _, d := range c.Network.AllowedDomains {
		if err := validateSandboxDomain(d); err != nil {
			return fmt.Errorf("sandbox.claude.network.allowed_domains: %w", err)
		}
	}
	return nil
}

func validateSandboxDomain(d string) error {
	if strings.TrimSpace(d) == "" {
		return fmt.Errorf("empty domain")
	}
	if strings.Contains(d, "/") {
		return fmt.Errorf("%q must be a domain, not a URL", d)
	}
	if d != "*" && strings.Contains(strings.TrimPrefix(d, "*."), "*") {
		return fmt.Errorf("invalid domain %q: a wildcard is only supported as a leading '*.'", d)
	}
	return nil
}

func warnSandboxWritePaths(fsCfg SandboxFilesystemConfig, warnOut io.Writer) {
	for _, p := range slices.Concat(fsCfg.AllowWrite, fsCfg.DenyWrite) {
		if strings.ContainsAny(strings.TrimSuffix(p, "/**"), "*?") {
			agentperms.Warnf(warnOut, "warning: sandbox write path %q has no effect on Linux and WSL2, which only support a trailing /**\n", p)
		}
	}
}

func decodeSandbox(ir *agentperms.IR) (SandboxConfig, error) {
	var cfg SandboxConfig
	if ok, err := ir.DecodeSandbox("claude", &cfg); err != nil {
		return SandboxConfig{}, err
	} else if !ok {
		return SandboxConfig{}, nil
	}
	if err := cfg.validate(); err != nil {
		return SandboxConfig{}, err
	}
	return cfg, nil
}
