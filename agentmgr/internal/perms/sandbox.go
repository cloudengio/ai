// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package perms

import (
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
)

// SandboxConfig defines the sandbox and execution mode settings for each agent.
// The agents support different settings and hence each has its own section.
type SandboxConfig struct {
	Claude ClaudeSandboxConfig `yaml:"claude,omitempty" json:"claude,omitempty"`
	Agy    AgySandboxConfig    `yaml:"agy,omitempty" json:"agy,omitempty"`
}

// ClaudeSandboxConfig defines Claude Code's Bash sandbox settings.
type ClaudeSandboxConfig struct {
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

// AgySandboxConfig defines agy's terminal sandbox and execution mode settings.
type AgySandboxConfig struct {
	Enabled *bool `yaml:"enabled,omitempty" json:"enabled,omitempty"`
	// ToolPermission is one of strict, request-review, proceed-in-sandbox or
	// always-proceed.
	ToolPermission string `yaml:"tool_permission,omitempty" json:"toolPermission,omitempty"`
	// AgentMode is one of default, accept-edits, plan or auto.
	AgentMode               string `yaml:"agent_mode,omitempty" json:"agentMode,omitempty"`
	AllowNonWorkspaceAccess *bool  `yaml:"allow_non_workspace_access,omitempty" json:"allowNonWorkspaceAccess,omitempty"`
}

// Keys, as dotted paths, for the sandbox settings in each agent's settings file.
const (
	claudeSandboxEnabled        = "sandbox.enabled"
	claudeSandboxFailIfUnavail  = "sandbox.failIfUnavailable"
	claudeSandboxAllowRead      = "sandbox.filesystem.allowRead"
	claudeSandboxDenyRead       = "sandbox.filesystem.denyRead"
	claudeSandboxAllowWrite     = "sandbox.filesystem.allowWrite"
	claudeSandboxDenyWrite      = "sandbox.filesystem.denyWrite"
	claudeSandboxAllowedDomains = "sandbox.network.allowedDomains"
	agySandboxEnabled           = "enableTerminalSandbox"
	agyToolPermission           = "toolPermission"
	agyAgentMode                = "agentMode"
	agyNonWorkspaceAccess       = "allowNonWorkspaceAccess"
)

// sandboxKeys lists the settings managed for each agent.
var sandboxKeys = map[string][]string{
	"claude": {
		claudeSandboxEnabled, claudeSandboxFailIfUnavail,
		claudeSandboxAllowRead, claudeSandboxDenyRead,
		claudeSandboxAllowWrite, claudeSandboxDenyWrite,
		claudeSandboxAllowedDomains,
	},
	"agy": {agySandboxEnabled, agyToolPermission, agyAgentMode, agyNonWorkspaceAccess},
}

// sandboxScalars lists the permitted values, ordered from the strictest to the
// loosest, of every setting that is not a list.
var sandboxScalars = map[string][]any{
	claudeSandboxEnabled:       {true, false},
	claudeSandboxFailIfUnavail: {true, false},
	agySandboxEnabled:          {true, false},
	agyNonWorkspaceAccess:      {false, true},
	agyToolPermission:          {"strict", "request-review", "proceed-in-sandbox", "always-proceed"},
	agyAgentMode:               {"plan", "", "accept-edits", "auto"}, // agy represents default as ""
}

// loosens reports whether changing key from old to updated relaxes it.
func loosens(key string, old, updated any) bool {
	order := sandboxScalars[key]
	o, u := slices.Index(order, old), slices.Index(order, updated)
	return o >= 0 && u > o
}

// SandboxSetting is a single setting in an agent's settings file. Key is a
// dotted path and Value is a bool, a string or a []string.
type SandboxSetting struct {
	Key   string
	Value any
}

func (s SandboxSetting) list() ([]string, bool) {
	l, ok := s.Value.([]string)
	return l, ok
}

// SandboxSettings is an ordered set of sandbox settings.
type SandboxSettings []SandboxSetting

func (ss SandboxSettings) lookup(key string) (SandboxSetting, bool) {
	i := slices.IndexFunc(ss, func(s SandboxSetting) bool { return s.Key == key })
	if i < 0 {
		return SandboxSetting{}, false
	}
	return ss[i], true
}

// Entries returns one 'key: value' string per scalar setting and per list item.
func (ss SandboxSettings) Entries() []string {
	var out []string
	for _, s := range ss {
		items, ok := s.list()
		if !ok {
			out = append(out, formatSandboxEntry(s.Key, s.Value))
			continue
		}
		for _, item := range items {
			out = append(out, formatSandboxEntry(s.Key, item))
		}
	}
	return out
}

func formatSandboxEntry(key string, value any) string {
	if value == "" {
		value = `""`
	}
	return fmt.Sprintf("%s: %v", key, value)
}

// MarshalJSON encodes the settings as an object keyed by dotted path, omitting
// empty lists.
func (ss SandboxSettings) MarshalJSON() ([]byte, error) {
	m := make(map[string]any, len(ss))
	for _, s := range ss {
		if l, ok := s.list(); ok && len(l) == 0 {
			continue
		}
		m[s.Key] = s.Value
	}
	return json.Marshal(m)
}

func appendBool(ss SandboxSettings, key string, v *bool) SandboxSettings {
	if v == nil {
		return ss
	}
	return append(ss, SandboxSetting{Key: key, Value: *v})
}

// settings returns nil if c is empty. Otherwise every list is included, even
// when empty, so that replace and analyze act on lists that are absent from c.
func (c ClaudeSandboxConfig) settings() SandboxSettings {
	var out SandboxSettings
	out = appendBool(out, claudeSandboxEnabled, c.Enabled)
	out = appendBool(out, claudeSandboxFailIfUnavail, c.FailIfUnavailable)
	empty := len(out) == 0
	for _, l := range []struct {
		key   string
		items []string
	}{
		{claudeSandboxAllowRead, c.Filesystem.AllowRead},
		{claudeSandboxDenyRead, c.Filesystem.DenyRead},
		{claudeSandboxAllowWrite, c.Filesystem.AllowWrite},
		{claudeSandboxDenyWrite, c.Filesystem.DenyWrite},
		{claudeSandboxAllowedDomains, c.Network.AllowedDomains},
	} {
		empty = empty && len(l.items) == 0
		out = append(out, SandboxSetting{Key: l.key, Value: dedupSorted(l.items)})
	}
	if empty {
		return nil
	}
	return out
}

func (c AgySandboxConfig) settings() SandboxSettings {
	var out SandboxSettings
	out = appendBool(out, agySandboxEnabled, c.Enabled)
	if c.ToolPermission != "" {
		out = append(out, SandboxSetting{Key: agyToolPermission, Value: c.ToolPermission})
	}
	if c.AgentMode != "" {
		out = append(out, SandboxSetting{Key: agyAgentMode, Value: agyAgentModeValue(c.AgentMode)})
	}
	return appendBool(out, agyNonWorkspaceAccess, c.AllowNonWorkspaceAccess)
}

func agyAgentModeValue(mode string) string {
	if mode == "default" {
		return ""
	}
	return mode
}

func validateSandboxConfig(cfg SandboxConfig) error {
	fsCfg := cfg.Claude.Filesystem
	for _, l := range []struct {
		name  string
		paths []string
	}{
		{"allow_read", fsCfg.AllowRead},
		{"deny_read", fsCfg.DenyRead},
		{"allow_write", fsCfg.AllowWrite},
		{"deny_write", fsCfg.DenyWrite},
	} {
		for _, p := range l.paths {
			if strings.TrimSpace(p) == "" {
				return fmt.Errorf("sandbox.claude.filesystem.%s: empty path", l.name)
			}
		}
	}
	for _, d := range cfg.Claude.Network.AllowedDomains {
		if err := validateSandboxDomain(d); err != nil {
			return fmt.Errorf("sandbox.claude.network.allowed_domains: %w", err)
		}
	}
	agy := cfg.Agy
	if agy.ToolPermission != "" && !slices.Contains(sandboxScalars[agyToolPermission], any(agy.ToolPermission)) {
		return fmt.Errorf("sandbox.agy.tool_permission: invalid value %q: expected strict, request-review, proceed-in-sandbox, or always-proceed", agy.ToolPermission)
	}
	if agy.AgentMode != "" && !slices.Contains(sandboxScalars[agyAgentMode], any(agyAgentModeValue(agy.AgentMode))) {
		return fmt.Errorf("sandbox.agy.agent_mode: invalid value %q: expected default, accept-edits, plan, or auto", agy.AgentMode)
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

// warnSandboxWritePaths warns of write paths that only take effect on macOS.
func warnSandboxWritePaths(fsCfg SandboxFilesystemConfig, warnOut io.Writer) {
	for _, p := range slices.Concat(fsCfg.AllowWrite, fsCfg.DenyWrite) {
		if strings.ContainsAny(strings.TrimSuffix(p, "/**"), "*?") {
			warnf(warnOut, "warning: sandbox write path %q has no effect on Linux and WSL2, which only support a trailing /**\n", p)
		}
	}
}

// ExtractSandbox returns the sandbox settings that are managed for agent and
// present in the document.
func (d *SettingsDoc) ExtractSandbox(agent string) (SandboxSettings, error) {
	var out SandboxSettings
	for _, key := range sandboxKeys[agent] {
		s, ok, err := d.sandboxSetting(key)
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, s)
		}
	}
	return out, nil
}

func (d *SettingsDoc) sandboxSetting(key string) (SandboxSetting, bool, error) {
	parent, name, err := d.parentObject(key, false)
	if err != nil || parent == nil {
		return SandboxSetting{}, false, err
	}
	raw, ok := parent[name]
	if !ok || raw == nil {
		return SandboxSetting{}, false, nil
	}
	order, scalar := sandboxScalars[key]
	if !scalar {
		items, err := extractStringSlice(parent, name, key)
		if err != nil {
			return SandboxSetting{}, false, err
		}
		return SandboxSetting{Key: key, Value: items}, true, nil
	}
	if want, got := fmt.Sprintf("%T", order[0]), fmt.Sprintf("%T", raw); want != got {
		return SandboxSetting{}, false, fmt.Errorf("%s: expected %s, got %s", key, want, got)
	}
	return SandboxSetting{Key: key, Value: raw}, true, nil
}

// parentObject returns the object containing the last component of the dotted
// path key, and that component. Missing objects are created if create is true,
// otherwise a nil object is returned.
func (d *SettingsDoc) parentObject(key string, create bool) (map[string]any, string, error) {
	parts := strings.Split(key, ".")
	last := len(parts) - 1
	m := d.root
	for i, part := range parts[:last] {
		raw, ok := m[part]
		if !ok || raw == nil {
			if !create {
				return nil, "", nil
			}
			raw = map[string]any{}
			m[part] = raw
		}
		child, ok := raw.(map[string]any)
		if !ok {
			return nil, "", fmt.Errorf("%s: expected object, got %T", strings.Join(parts[:i+1], "."), raw)
		}
		m = child
	}
	return m, parts[last], nil
}

// set stores s in the document, or removes it if it is an empty list.
func (d *SettingsDoc) set(s SandboxSetting) error {
	l, isList := s.list()
	remove := isList && len(l) == 0
	parent, name, err := d.parentObject(s.Key, !remove)
	if err != nil {
		return err
	}
	if remove {
		delete(parent, name)
		return nil
	}
	parent[name] = s.Value
	return nil
}

// ApplySandbox applies the generated sandbox settings to doc, which is
// unchanged if there are none. List items already present in globalDoc, when it
// is non-nil, are omitted.
//
// If replace is true the settings are overwritten, and lists that are not in
// generated are removed. Otherwise lists are combined, and policy determines
// what happens to a value that would loosen the one in effect: ConflictDenyWins
// leaves it as is, ConflictError returns an error and ConflictKeep applies it.
func ApplySandbox(doc, globalDoc *SettingsDoc, generated *AgentPermissions, replace bool, policy ConflictPolicy, warnOut io.Writer) error {
	for _, s := range generated.Sandbox {
		local, inLocal, err := doc.sandboxSetting(s.Key)
		if err != nil {
			return err
		}
		var global SandboxSetting
		var inGlobal bool
		if globalDoc != nil {
			if global, inGlobal, err = globalDoc.sandboxSetting(s.Key); err != nil {
				return err
			}
		}
		if items, ok := s.list(); ok {
			globalItems, _ := global.list()
			items = filterOut(items, toSet(globalItems))
			if !replace {
				existing, _ := local.list()
				items = mergeSlices(existing, items)
			}
			s.Value = items
		} else if !replace && (inLocal || inGlobal) {
			current := global
			if inLocal {
				current = local
			}
			skip, err := resolveLoosening(current, s, policy, warnOut)
			if err != nil {
				return err
			}
			if skip {
				continue
			}
		}
		if err := doc.set(s); err != nil {
			return err
		}
	}
	return nil
}

func resolveLoosening(current, updated SandboxSetting, policy ConflictPolicy, warnOut io.Writer) (skip bool, err error) {
	if !loosens(updated.Key, current.Value, updated.Value) {
		return false, nil
	}
	from, to := formatSandboxEntry(current.Key, current.Value), formatSandboxEntry(updated.Key, updated.Value)
	switch policy {
	case ConflictError:
		return false, fmt.Errorf("conflict: generated %q is less strict than existing %q", to, from)
	case ConflictDenyWins:
		warnf(warnOut, "warning: keeping existing %q because generated %q is less strict\n", from, to)
		return true, nil
	}
	warnf(warnOut, "warning: replacing existing %q with less strict %q\n", from, to)
	return false, nil
}

// combineSandbox returns the installed value of every setting in generated and
// the scope that each of the resulting entries came from. Lists are combined
// across scopes, for all other settings the local value overrides the global one.
func combineSandbox(global, local *ShowScopeEntry, generated SandboxSettings) (SandboxSettings, map[string]string) {
	var out SandboxSettings
	scopes := map[string]string{}
	for _, g := range generated {
		pick := func(e *ShowScopeEntry) *ShowScopeEntry {
			if e == nil {
				return nil
			}
			s, ok := e.Sandbox.lookup(g.Key)
			if !ok {
				return nil
			}
			return &ShowScopeEntry{Sandbox: SandboxSettings{s}}
		}
		gScope, lScope := pick(global), pick(local)
		_, isList := g.list()
		if !isList && lScope != nil {
			gScope = nil
		}
		_, entryScopes := combineScopedRules(gScope, lScope, func(e *ShowScopeEntry) []string { return e.Sandbox.Entries() })
		for k, v := range entryScopes {
			scopes[k] = v
		}
		if isList {
			items, _ := combineScopedRules(gScope, lScope, func(e *ShowScopeEntry) []string {
				l, _ := e.Sandbox[0].list()
				return l
			})
			out = append(out, SandboxSetting{Key: g.Key, Value: dedupSorted(items)})
			continue
		}
		for _, e := range []*ShowScopeEntry{gScope, lScope} {
			if e != nil {
				out = append(out, e.Sandbox[0])
			}
		}
	}
	return out, scopes
}
