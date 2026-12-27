// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package agentperms

import (
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
)

// SandboxSpec describes the sandbox settings managed for a specific agent.
type SandboxSpec struct {
	// Keys lists the dotted-path setting keys managed for the agent.
	Keys []string
	// Scalars maps each non-list setting key to its permitted values, ordered
	// from strictest to loosest.
	Scalars map[string][]any
}

// loosens reports whether changing key from old to updated relaxes it.
func (s SandboxSpec) loosens(key string, old, updated any) bool {
	order := s.Scalars[key]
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

// AppendBoolSandbox appends a boolean sandbox setting if v is non-nil.
func AppendBoolSandbox(ss SandboxSettings, key string, v *bool) SandboxSettings {
	if v == nil {
		return ss
	}
	return append(ss, SandboxSetting{Key: key, Value: *v})
}

// ExtractSandbox returns the sandbox settings that are managed by spec and
// present in the document.
func (d *SettingsDoc) ExtractSandbox(spec SandboxSpec) (SandboxSettings, error) {
	var out SandboxSettings
	for _, key := range spec.Keys {
		s, ok, err := d.sandboxSetting(spec, key)
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, s)
		}
	}
	return out, nil
}

func (d *SettingsDoc) sandboxSetting(spec SandboxSpec, key string) (SandboxSetting, bool, error) {
	parent, name, err := d.parentObject(key, false)
	if err != nil || parent == nil {
		return SandboxSetting{}, false, err
	}
	raw, ok := parent[name]
	if !ok || raw == nil {
		return SandboxSetting{}, false, nil
	}
	order, scalar := spec.Scalars[key]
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
// An empty policy means ConflictDenyWins.
func ApplySandbox(doc, globalDoc *SettingsDoc, spec SandboxSpec, generated *AgentPermissions, replace bool, policy ConflictPolicy, warnOut io.Writer) error {
	policy, err := policy.Normalize()
	if err != nil {
		return err
	}
	for _, s := range generated.Sandbox {
		local, inLocal, err := doc.sandboxSetting(spec, s.Key)
		if err != nil {
			return err
		}
		var global SandboxSetting
		var inGlobal bool
		if globalDoc != nil {
			if global, inGlobal, err = globalDoc.sandboxSetting(spec, s.Key); err != nil {
				return err
			}
		}
		if items, ok := s.list(); ok {
			globalItems, _ := global.list()
			items = filterOut(items, ToSet(globalItems))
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
			skip, err := resolveLoosening(spec, current, s, policy, warnOut)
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

func resolveLoosening(spec SandboxSpec, current, updated SandboxSetting, policy ConflictPolicy, warnOut io.Writer) (skip bool, err error) {
	if !spec.loosens(updated.Key, current.Value, updated.Value) {
		return false, nil
	}
	from, to := formatSandboxEntry(current.Key, current.Value), formatSandboxEntry(updated.Key, updated.Value)
	switch policy {
	case ConflictError:
		return false, fmt.Errorf("conflict: generated %q is less strict than existing %q", to, from)
	case ConflictDenyWins:
		Warnf(warnOut, "warning: keeping existing %q because generated %q is less strict\n", from, to)
		return true, nil
	}
	Warnf(warnOut, "warning: replacing existing %q with less strict %q\n", from, to)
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
			out = append(out, SandboxSetting{Key: g.Key, Value: DedupSorted(items)})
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
