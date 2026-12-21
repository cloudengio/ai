// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package perms

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
)

// ResolveGlobalAndLocalPaths returns the default global and local settings
// file paths for the given agent.
func ResolveGlobalAndLocalPaths(agent string) (globalPath, localPath string, err error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", "", fmt.Errorf("cannot determine home directory: %w", err)
	}
	switch agent {
	case "claude":
		return filepath.Join(home, ".claude", "settings.json"),
			findRepoRelative(filepath.Join(".claude", "settings.local.json")), nil
	case "agy":
		return filepath.Join(home, ".gemini", "antigravity-cli", "settings.json"),
			findRepoRelative(filepath.Join(".gemini", "settings.json")), nil
	default:
		return "", "", fmt.Errorf("unknown agent %q", agent)
	}
}

// ResolveClaudeStatePath returns the default path to ~/.claude.json.
func ResolveClaudeStatePath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("cannot determine home directory: %w", err)
	}
	return filepath.Join(home, ".claude.json"), nil
}

// findRepoRelative searches the current working directory and its ancestors (up
// to and including a .git root) for rel, returning rel as-is if not found.
func findRepoRelative(rel string) string {
	cwd, err := os.Getwd()
	if err != nil {
		return rel
	}
	dir := cwd
	for {
		candidate := filepath.Join(dir, rel)
		if _, err := os.Stat(candidate); err == nil {
			return candidate
		}
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return rel
}

// SettingsDoc wraps an agent settings.json document while preserving all
// unrelated top-level and nested permissions keys.
type SettingsDoc struct {
	root map[string]any
}

// LoadSettings reads a JSON settings file, returning an empty document with
// exists=false if the file does not exist.
func LoadSettings(path string) (*SettingsDoc, bool, error) {
	data, err := os.ReadFile(path) //#nosec G304 -- path is user-specified config target
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return &SettingsDoc{root: map[string]any{}}, false, nil
		}
		return nil, false, err
	}
	root := map[string]any{}
	if len(data) > 0 {
		if err := json.Unmarshal(data, &root); err != nil {
			return nil, true, fmt.Errorf("parsing %s: %w", path, err)
		}
	}
	if root == nil {
		root = map[string]any{}
	}
	return &SettingsDoc{root: root}, true, nil
}

// ExtractPermissions returns the allow, ask, and deny string slices from
// root["permissions"].
func (d *SettingsDoc) ExtractPermissions() (allow, ask, deny []string, err error) {
	rawPerms, ok := d.root["permissions"]
	if !ok || rawPerms == nil {
		return nil, nil, nil, nil
	}
	pmap, ok := rawPerms.(map[string]any)
	if !ok {
		return nil, nil, nil, fmt.Errorf("expected permissions to be a JSON object, got %T", rawPerms)
	}
	if allow, err = extractStringSlice(pmap, "allow"); err != nil {
		return nil, nil, nil, err
	}
	if ask, err = extractStringSlice(pmap, "ask"); err != nil {
		return nil, nil, nil, err
	}
	if deny, err = extractStringSlice(pmap, "deny"); err != nil {
		return nil, nil, nil, err
	}
	return allow, ask, deny, nil
}

func extractStringSlice(m map[string]any, key string) ([]string, error) {
	raw, ok := m[key]
	if !ok || raw == nil {
		return nil, nil
	}
	switch items := raw.(type) {
	case []string:
		return slices.Clone(items), nil
	case []any:
		out := make([]string, 0, len(items))
		for i, item := range items {
			s, ok := item.(string)
			if !ok {
				return nil, fmt.Errorf("permissions.%s[%d]: expected string, got %T", key, i, item)
			}
			out = append(out, s)
		}
		return out, nil
	default:
		return nil, fmt.Errorf("permissions.%s: expected array, got %T", key, raw)
	}
}

// SetPermissions updates permissions.{allow,ask,deny} in the document while
// preserving all other keys in root and permissions.
func (d *SettingsDoc) SetPermissions(allow, ask, deny []string) {
	pmap, ok := d.root["permissions"].(map[string]any)
	if !ok || pmap == nil {
		pmap = map[string]any{}
	}
	setOrDeleteSlice(pmap, "allow", allow)
	setOrDeleteSlice(pmap, "ask", ask)
	setOrDeleteSlice(pmap, "deny", deny)
	d.root["permissions"] = pmap
}

// ExtractTrustedWorkspaces returns the top-level trustedWorkspaces list from root.
func (d *SettingsDoc) ExtractTrustedWorkspaces() ([]string, error) {
	return extractStringSlice(d.root, "trustedWorkspaces")
}

// SetTrustedWorkspaces updates or removes top-level trustedWorkspaces in root.
func (d *SettingsDoc) SetTrustedWorkspaces(paths []string) {
	setOrDeleteSlice(d.root, "trustedWorkspaces", paths)
}

// ExtractClaudeTrustedWorkspaces returns sorted project paths in ~/.claude.json
// that have hasTrustDialogAccepted set to true.
func (d *SettingsDoc) ExtractClaudeTrustedWorkspaces() ([]string, error) {
	rawProjects, ok := d.root["projects"]
	if !ok || rawProjects == nil {
		return nil, nil
	}
	pmap, ok := rawProjects.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("projects: expected object, got %T", rawProjects)
	}
	var out []string
	for path, rawEntry := range pmap {
		entry, ok := rawEntry.(map[string]any)
		if !ok {
			continue
		}
		if accepted, ok := entry["hasTrustDialogAccepted"].(bool); ok && accepted {
			out = append(out, path)
		}
	}
	slices.Sort(out)
	return out, nil
}

// SetClaudeProjectTrust sets hasTrustDialogAccepted for path in root["projects"],
// preserving all other fields on both root and the project entry.
func (d *SettingsDoc) SetClaudeProjectTrust(projectPath string, accepted bool) error {
	var pmap map[string]any
	if raw, ok := d.root["projects"]; ok && raw != nil {
		var isMap bool
		pmap, isMap = raw.(map[string]any)
		if !isMap {
			return fmt.Errorf("projects: expected object, got %T", raw)
		}
	} else {
		pmap = map[string]any{}
	}
	var entry map[string]any
	if rawEntry, ok := pmap[projectPath]; ok && rawEntry != nil {
		var isMap bool
		entry, isMap = rawEntry.(map[string]any)
		if !isMap {
			return fmt.Errorf("projects[%q]: expected object, got %T", projectPath, rawEntry)
		}
	} else {
		entry = map[string]any{}
	}
	entry["hasTrustDialogAccepted"] = accepted
	pmap[projectPath] = entry
	d.root["projects"] = pmap
	return nil
}

// ApplyClaudeSandbox applies sb to top-level root["sandbox"] in Claude settings.
func (d *SettingsDoc) ApplyClaudeSandbox(sb *SandboxConfig) {
	if sb == nil || sb.Empty() {
		return
	}
	smap, ok := d.root["sandbox"].(map[string]any)
	if !ok || smap == nil {
		smap = map[string]any{}
	}
	if sb.FailIfUnavailable != nil {
		smap["failIfUnavailable"] = *sb.FailIfUnavailable
	}
	applyClaudeSandboxFS(smap, sb.Filesystem)
	if len(sb.Network.AllowedDomains) > 0 {
		netMap, ok := smap["network"].(map[string]any)
		if !ok || netMap == nil {
			netMap = map[string]any{}
		}
		netMap["allowedDomains"] = slices.Clone(sb.Network.AllowedDomains)
		smap["network"] = netMap
	}
	if len(smap) > 0 {
		d.root["sandbox"] = smap
	}
}

func applyClaudeSandboxFS(smap map[string]any, fsCfg SandboxFilesystemConfig) {
	if len(fsCfg.AllowRead) == 0 && len(fsCfg.DenyRead) == 0 && len(fsCfg.AllowWrite) == 0 && len(fsCfg.DenyWrite) == 0 {
		return
	}
	fsMap, ok := smap["filesystem"].(map[string]any)
	if !ok || fsMap == nil {
		fsMap = map[string]any{}
	}
	if len(fsCfg.AllowRead) > 0 {
		fsMap["allowRead"] = slices.Clone(fsCfg.AllowRead)
	}
	if len(fsCfg.DenyRead) > 0 {
		fsMap["denyRead"] = slices.Clone(fsCfg.DenyRead)
	}
	if len(fsCfg.AllowWrite) > 0 {
		fsMap["allowWrite"] = slices.Clone(fsCfg.AllowWrite)
	}
	if len(fsCfg.DenyWrite) > 0 {
		fsMap["denyWrite"] = slices.Clone(fsCfg.DenyWrite)
	}
	smap["filesystem"] = fsMap
}

// ApplyAgySandbox applies agy sandbox and execution mode fields to root.
func (d *SettingsDoc) ApplyAgySandbox(sb *SandboxConfig) {
	if sb == nil || sb.Empty() {
		return
	}
	if sb.Enabled != nil {
		d.root["enableTerminalSandbox"] = *sb.Enabled
	}
	if sb.ToolPermission != "" {
		d.root["toolPermission"] = sb.ToolPermission
	}
	if sb.AgentMode != "" {
		d.root["agentMode"] = sb.AgentMode
	}
	if sb.AllowNonWorkspaceAccess != nil {
		d.root["allowNonWorkspaceAccess"] = *sb.AllowNonWorkspaceAccess
	}
}

func setOrDeleteSlice(m map[string]any, key string, vals []string) {
	if len(vals) == 0 {
		delete(m, key)
		return
	}
	m[key] = vals
}

// MarshalIndent encodes the document as formatted JSON with a trailing newline.
func (d *SettingsDoc) MarshalIndent() ([]byte, error) {
	b, err := json.MarshalIndent(d.root, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// WriteAtomic writes the document to path atomically via a temporary file in the
// same directory, optionally creating a .bak backup of an existing file.
func (d *SettingsDoc) WriteAtomic(path string, backup bool) error {
	data, err := d.MarshalIndent()
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	if backup {
		if orig, err := os.ReadFile(path); err == nil { //#nosec G304 -- path is user-specified config target
			if err := os.WriteFile(path+".bak", orig, 0o600); err != nil { //#nosec G304,G703 -- backup adjacent to target
				return fmt.Errorf("writing backup %s.bak: %w", path, err)
			}
		} else if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	tmp, err := os.CreateTemp(dir, ".agentmgr-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil { //#nosec G703 -- tmpName is created in dir of target path
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}
