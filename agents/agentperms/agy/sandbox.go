// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package agy

import (
	"fmt"
	"slices"

	"cloudeng.io/ai/agents/agentperms"
)

// SandboxConfig defines agy's terminal sandbox and execution mode settings.
type SandboxConfig struct {
	Enabled *bool `yaml:"enabled,omitempty" json:"enabled,omitempty"`
	// ToolPermission is one of strict, request-review, proceed-in-sandbox or
	// always-proceed.
	ToolPermission string `yaml:"tool_permission,omitempty" json:"toolPermission,omitempty"`
	// AgentMode is one of default, accept-edits, plan or auto.
	AgentMode               string `yaml:"agent_mode,omitempty" json:"agentMode,omitempty"`
	AllowNonWorkspaceAccess *bool  `yaml:"allow_non_workspace_access,omitempty" json:"allowNonWorkspaceAccess,omitempty"`
}

const (
	sandboxEnabled     = "enableTerminalSandbox"
	toolPermission     = "toolPermission"
	agentMode          = "agentMode"
	nonWorkspaceAccess = "allowNonWorkspaceAccess"
)

var sandboxSpec = agentperms.SandboxSpec{
	Keys: []string{sandboxEnabled, toolPermission, agentMode, nonWorkspaceAccess},
	Scalars: map[string][]any{
		sandboxEnabled:     {true, false},
		nonWorkspaceAccess: {false, true},
		toolPermission:     {"strict", "request-review", "proceed-in-sandbox", "always-proceed"},
		agentMode:          {"plan", "", "accept-edits", "auto"}, // agy represents default as ""
	},
}

func (c SandboxConfig) settings() agentperms.SandboxSettings {
	var out agentperms.SandboxSettings
	out = agentperms.AppendBoolSandbox(out, sandboxEnabled, c.Enabled)
	if c.ToolPermission != "" {
		out = append(out, agentperms.SandboxSetting{Key: toolPermission, Value: c.ToolPermission})
	}
	if c.AgentMode != "" {
		out = append(out, agentperms.SandboxSetting{Key: agentMode, Value: agentModeValue(c.AgentMode)})
	}
	return agentperms.AppendBoolSandbox(out, nonWorkspaceAccess, c.AllowNonWorkspaceAccess)
}

func agentModeValue(mode string) string {
	if mode == "default" {
		return ""
	}
	return mode
}

func (c SandboxConfig) validate() error {
	if c.ToolPermission != "" && !slices.Contains(sandboxSpec.Scalars[toolPermission], any(c.ToolPermission)) {
		return fmt.Errorf("sandbox.agy.tool_permission: invalid value %q: expected strict, request-review, proceed-in-sandbox, or always-proceed", c.ToolPermission)
	}
	if c.AgentMode != "" && !slices.Contains(sandboxSpec.Scalars[agentMode], any(agentModeValue(c.AgentMode))) {
		return fmt.Errorf("sandbox.agy.agent_mode: invalid value %q: expected default, accept-edits, plan, or auto", c.AgentMode)
	}
	return nil
}

func decodeSandbox(ir *agentperms.IR) (SandboxConfig, error) {
	var cfg SandboxConfig
	if ok, err := ir.DecodeSandbox("agy", &cfg); err != nil {
		return SandboxConfig{}, err
	} else if !ok {
		return SandboxConfig{}, nil
	}
	if err := cfg.validate(); err != nil {
		return SandboxConfig{}, err
	}
	return cfg, nil
}
