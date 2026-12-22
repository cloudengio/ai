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

// ConflictPolicy controls how Merge handles rules that appear in opposing lists.
type ConflictPolicy string

const (
	ConflictDenyWins ConflictPolicy = "deny-wins"
	ConflictKeep     ConflictPolicy = "keep"
	ConflictError    ConflictPolicy = "error"
)

// ParseConflictPolicy parses a conflict policy flag value.
func ParseConflictPolicy(s string) (ConflictPolicy, error) {
	switch ConflictPolicy(s) {
	case ConflictDenyWins, ConflictKeep, ConflictError:
		return ConflictPolicy(s), nil
	default:
		return "", fmt.Errorf("invalid conflict policy %q: expected deny-wins, keep, or error", s)
	}
}

// Merge combines generated permissions into doc according to conflictPolicy.
// If globalDoc is non-nil, rules already present in globalDoc are not
// duplicated into doc and conflicts with globalDoc are reported/enforced.
func Merge(doc *SettingsDoc, generated *AgentPermissions, policy ConflictPolicy, warnOut io.Writer) error {
	return MergeWithGlobal(doc, nil, generated, policy, warnOut)
}

// MergeWithGlobal combines generated permissions into doc while consulting
// globalDoc (when non-nil) to avoid duplicating global rules and to surface
// conflicts with global permissions.
func MergeWithGlobal(doc, globalDoc *SettingsDoc, generated *AgentPermissions, policy ConflictPolicy, warnOut io.Writer) error {
	effective := generated
	if globalDoc != nil {
		var err error
		effective, err = filterAgainstGlobal(globalDoc, generated, policy, warnOut)
		if err != nil {
			return err
		}
	}

	allow, ask, deny, err := doc.ExtractPermissions()
	if err != nil {
		return err
	}

	genDenySet := toSet(effective.Deny)
	existingDenySet := toSet(deny)

	if allow, err = removeGeneratedDeny("allow", allow, genDenySet, policy, warnOut); err != nil {
		return err
	}
	if ask, err = removeGeneratedDeny("ask", ask, genDenySet, policy, warnOut); err != nil {
		return err
	}
	genAllow, err := filterDenied("allow", "existing", effective.Allow, existingDenySet, policy, warnOut)
	if err != nil {
		return err
	}
	genAsk, err := filterDenied("ask", "existing", effective.Ask, existingDenySet, policy, warnOut)
	if err != nil {
		return err
	}

	mergedAllow := mergeSlices(allow, genAllow)
	mergedAsk := mergeSlices(ask, genAsk)
	mergedDeny := mergeSlices(deny, effective.Deny)
	askSet := toSet(mergedAsk)
	for _, r := range mergedAllow {
		if askSet[r] {
			warnf(warnOut, "notice: rule %q is in both allow and ask, ask takes precedence\n", r)
		}
	}
	doc.SetPermissions(mergedAllow, mergedAsk, mergedDeny)
	return nil
}

// MergeAgyTrusted updates trustedWorkspaces in doc (and consults globalDoc
// when non-nil) for agy settings.
func MergeAgyTrusted(doc, globalDoc *SettingsDoc, generated *AgentPermissions, policy ConflictPolicy, warnOut io.Writer) error {
	return mergeTrustedWorkspaces(doc, globalDoc, generated, policy, warnOut)
}

func mergeTrustedWorkspaces(doc, globalDoc *SettingsDoc, generated *AgentPermissions, policy ConflictPolicy, warnOut io.Writer) error {
	if len(generated.TrustedWorkspaces) == 0 && len(generated.UntrustedWorkspaces) == 0 {
		return nil
	}
	existing, err := doc.ExtractTrustedWorkspaces()
	if err != nil {
		return err
	}
	var globalSet map[string]bool
	if globalDoc != nil {
		gTrusted, err := globalDoc.ExtractTrustedWorkspaces()
		if err != nil {
			return err
		}
		globalSet = toSet(gTrusted)
	}
	untrustedSet := toSet(generated.UntrustedWorkspaces)
	if policy == ConflictError {
		for _, p := range existing {
			if untrustedSet[p] {
				return fmt.Errorf("conflict: trusted workspace %q is negated by !agy_trusted", p)
			}
		}
	}
	if policy == ConflictDenyWins {
		existing = filterOut(existing, untrustedSet)
	}
	var toAdd []string
	for _, p := range generated.TrustedWorkspaces {
		if untrustedSet[p] {
			if policy == ConflictError {
				return fmt.Errorf("conflict: workspace %q is both trusted and untrusted", p)
			}
			if warnOut != nil {
				_, _ = fmt.Fprintf(warnOut, "warning: skipping agy_trusted(%q) because !agy_trusted(%q) is set\n", p, p)
			}
			continue
		}
		if globalSet[p] {
			continue
		}
		toAdd = append(toAdd, p)
	}
	doc.SetTrustedWorkspaces(mergeSlices(existing, toAdd))
	return nil
}

func filterAgainstGlobal(globalDoc *SettingsDoc, generated *AgentPermissions, policy ConflictPolicy, warnOut io.Writer) (*AgentPermissions, error) {
	gAllow, gAsk, gDeny, err := globalDoc.ExtractPermissions()
	if err != nil {
		return nil, err
	}
	gAllowSet := toSet(gAllow)
	gAskSet := toSet(gAsk)
	gDenySet := toSet(gDeny)

	if err := checkGlobalAllowConflicts(generated.Deny, gAllowSet, gAskSet, policy, warnOut); err != nil {
		return nil, err
	}

	out := &AgentPermissions{}
	if out.Allow, err = filterDenied("allow", "global", generated.Allow, gDenySet, policy, warnOut); err != nil {
		return nil, err
	}
	if out.Ask, err = filterDenied("ask", "global", generated.Ask, gDenySet, policy, warnOut); err != nil {
		return nil, err
	}
	out.Allow = filterOut(out.Allow, gAllowSet)
	out.Ask = filterOut(out.Ask, gAskSet)
	out.Deny = filterOut(generated.Deny, gDenySet)
	return out, nil
}

// filterDenied removes generated rules that are in denySet, which is the deny
// list for scope, according to policy.
func filterDenied(kind, scope string, rules []string, denySet map[string]bool, policy ConflictPolicy, warnOut io.Writer) ([]string, error) {
	var out []string
	for _, r := range rules {
		if denySet[r] {
			switch policy {
			case ConflictError:
				return nil, fmt.Errorf("conflict: rule %q is in %s deny and generated %s", r, scope, kind)
			case ConflictDenyWins:
				warnf(warnOut, "warning: skipping generated %s %q because it is in %s deny\n", kind, r, scope)
				continue
			}
		}
		out = append(out, r)
	}
	return out, nil
}

func checkGlobalAllowConflicts(genDeny []string, gAllowSet, gAskSet map[string]bool, policy ConflictPolicy, warnOut io.Writer) error {
	for _, r := range genDeny {
		if !gAllowSet[r] && !gAskSet[r] {
			continue
		}
		switch policy {
		case ConflictError:
			return fmt.Errorf("conflict: rule %q is in global allow/ask and generated deny", r)
		case ConflictDenyWins:
			if warnOut != nil {
				_, _ = fmt.Fprintf(warnOut, "warning: rule %q is in global allow/ask and will be overridden by local deny\n", r)
			}
		}
	}
	return nil
}

// removeGeneratedDeny removes existing rules that are in the generated deny list
// according to policy.
func removeGeneratedDeny(kind string, rules []string, genDenySet map[string]bool, policy ConflictPolicy, warnOut io.Writer) ([]string, error) {
	var out []string
	for _, r := range rules {
		if genDenySet[r] {
			switch policy {
			case ConflictError:
				return nil, fmt.Errorf("conflict: rule %q is in existing %s and generated deny", r, kind)
			case ConflictDenyWins:
				warnf(warnOut, "notice: removing %q from %s because it is in generated deny\n", r, kind)
				continue
			}
		}
		out = append(out, r)
	}
	return out, nil
}

// warnf writes a formatted message to w if it is non-nil.
func warnf(w io.Writer, format string, args ...any) {
	if w != nil {
		_, _ = fmt.Fprintf(w, format, args...)
	}
}

func toSet(items []string) map[string]bool {
	s := make(map[string]bool, len(items))
	for _, item := range items {
		s[item] = true
	}
	return s
}

func filterOut(items []string, remove map[string]bool) []string {
	var out []string
	for _, item := range items {
		if !remove[item] {
			out = append(out, item)
		}
	}
	return out
}

func mergeSlices(existing, added []string) []string {
	seen := toSet(existing)
	out := slices.Clone(existing)
	var extra []string
	for _, item := range added {
		if !seen[item] {
			seen[item] = true
			extra = append(extra, item)
		}
	}
	slices.Sort(extra)
	return append(out, extra...)
}

// Replace overwrites doc's allow and deny lists with generated. The ask list is
// also overwritten if generated has ask rules or clearAsk is true, otherwise it
// is preserved.
func Replace(doc *SettingsDoc, generated *AgentPermissions, clearAsk bool) error {
	return ReplaceWithGlobal(doc, nil, generated, clearAsk, nil)
}

// ReplaceWithGlobal is like Replace but omits rules already present in globalDoc
// when globalDoc is non-nil.
func ReplaceWithGlobal(doc, globalDoc *SettingsDoc, generated *AgentPermissions, clearAsk bool, warnOut io.Writer) error {
	effective := generated
	if globalDoc != nil {
		var err error
		effective, err = filterAgainstGlobal(globalDoc, generated, ConflictDenyWins, warnOut)
		if err != nil {
			return err
		}
	}
	_, ask, _, err := doc.ExtractPermissions()
	if err != nil {
		return err
	}
	if clearAsk || len(generated.Ask) > 0 {
		ask = slices.Clone(effective.Ask)
	}
	doc.SetPermissions(slices.Clone(effective.Allow), ask, slices.Clone(effective.Deny))
	return nil
}

// ReplaceAgyTrusted replaces trustedWorkspaces in doc when generated has
// trusted_workspace rules, omitting any already present in globalDoc.
func ReplaceAgyTrusted(doc, globalDoc *SettingsDoc, generated *AgentPermissions) error {
	if len(generated.TrustedWorkspaces) == 0 && len(generated.UntrustedWorkspaces) == 0 {
		return nil
	}
	untrustedSet := toSet(generated.UntrustedWorkspaces)
	var gSet map[string]bool
	if globalDoc != nil {
		gTrusted, err := globalDoc.ExtractTrustedWorkspaces()
		if err != nil {
			return err
		}
		gSet = toSet(gTrusted)
	}
	var out []string
	for _, p := range generated.TrustedWorkspaces {
		if !untrustedSet[p] && !gSet[p] {
			out = append(out, p)
		}
	}
	doc.SetTrustedWorkspaces(out)
	return nil
}

// ApplyClaudeTrusted updates projects[path].hasTrustDialogAccepted in a
// ~/.claude.json SettingsDoc for merge (replace=false) or replace (replace=true).
func ApplyClaudeTrusted(claudeDoc *SettingsDoc, generated *AgentPermissions, replace bool, policy ConflictPolicy, warnOut io.Writer) error {
	if len(generated.TrustedWorkspaces) == 0 && len(generated.UntrustedWorkspaces) == 0 {
		return nil
	}
	existing, err := claudeDoc.ExtractClaudeTrustedWorkspaces()
	if err != nil {
		return err
	}
	untrustedSet := toSet(generated.UntrustedWorkspaces)
	trustedSet := toSet(generated.TrustedWorkspaces)

	if err := checkClaudeTrustConflicts(existing, generated.TrustedWorkspaces, untrustedSet, policy, warnOut); err != nil {
		return err
	}
	if err := clearClaudeUntrusted(claudeDoc, existing, generated.UntrustedWorkspaces, trustedSet, untrustedSet, replace, policy); err != nil {
		return err
	}
	for _, p := range generated.TrustedWorkspaces {
		if untrustedSet[p] {
			continue
		}
		if err := claudeDoc.SetClaudeProjectTrust(p, true); err != nil {
			return err
		}
	}
	return nil
}

func clearClaudeUntrusted(claudeDoc *SettingsDoc, existing, untrusted []string, trustedSet, untrustedSet map[string]bool, replace bool, policy ConflictPolicy) error {
	if replace {
		for _, p := range existing {
			if !trustedSet[p] || untrustedSet[p] {
				if err := claudeDoc.SetClaudeProjectTrust(p, false); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if policy == ConflictDenyWins {
		for _, p := range untrusted {
			if err := claudeDoc.SetClaudeProjectTrust(p, false); err != nil {
				return err
			}
		}
	}
	return nil
}

func checkClaudeTrustConflicts(existing, genTrusted []string, untrustedSet map[string]bool, policy ConflictPolicy, warnOut io.Writer) error {
	for _, p := range existing {
		if !untrustedSet[p] {
			continue
		}
		if policy == ConflictError {
			return fmt.Errorf("conflict: trusted workspace %q in ~/.claude.json is negated by !trusted_workspace", p)
		}
	}
	for _, p := range genTrusted {
		if !untrustedSet[p] {
			continue
		}
		switch policy {
		case ConflictError:
			return fmt.Errorf("conflict: workspace %q is both trusted and untrusted", p)
		case ConflictDenyWins:
			if warnOut != nil {
				_, _ = fmt.Fprintf(warnOut, "warning: skipping trusted_workspace(%q) because !trusted_workspace(%q) is set\n", p, p)
			}
		}
	}
	return nil
}

// RuleGroup holds the rules and sandbox settings for an analyze direction.
type RuleGroup struct {
	Allow             []string `json:"allow,omitempty"`
	Ask               []string `json:"ask,omitempty"`
	Deny              []string `json:"deny,omitempty"`
	TrustedWorkspaces []string `json:"trustedWorkspaces,omitempty"`
	Sandbox           []string `json:"sandbox,omitempty"`
}

// Empty reports whether every list in g is empty.
func (g RuleGroup) Empty() bool {
	return len(g.Allow) == 0 && len(g.Ask) == 0 && len(g.Deny) == 0 && len(g.TrustedWorkspaces) == 0 && len(g.Sandbox) == 0
}

// AnalyzeResult holds the two-way analysis between agent permissions and YAML permissions.
type AnalyzeResult struct {
	Global      *ShowScopeEntry `json:"global,omitempty"`
	Local       *ShowScopeEntry `json:"local,omitempty"`
	InAgentOnly RuleGroup       `json:"in_agent_only"`
	InYAMLOnly  RuleGroup       `json:"in_yaml_only"`
	InBoth      RuleGroup       `json:"in_both,omitempty"`
	Conflicts   []string        `json:"conflicts,omitempty"`

	allowScopes   map[string]string
	askScopes     map[string]string
	denyScopes    map[string]string
	trustedScopes map[string]string
	sandboxScopes map[string]string
}

// Equal reports whether agent and YAML permissions match with no conflicts.
func (r *AnalyzeResult) Equal() bool {
	return r.InAgentOnly.Empty() && r.InYAMLOnly.Empty() && len(r.Conflicts) == 0
}

// AnalyzeScopes analyzes the combined permissions from global and/or local
// against generated YAML permissions, tracking which scope each existing rule came from.
func AnalyzeScopes(global, local *ShowScopeEntry, generated *AgentPermissions) *AnalyzeResult {
	allow, allowScopes := combineScopedRules(global, local, func(e *ShowScopeEntry) []string { return e.Allow })
	ask, askScopes := combineScopedRules(global, local, func(e *ShowScopeEntry) []string { return e.Ask })
	deny, denyScopes := combineScopedRules(global, local, func(e *ShowScopeEntry) []string { return e.Deny })
	trusted, trustedScopes := combineScopedRules(global, local, func(e *ShowScopeEntry) []string { return e.TrustedWorkspaces })

	allowAgentOnly, allowYAMLOnly, allowBoth := diffSets(allow, generated.Allow)
	askAgentOnly, askYAMLOnly, askBoth := diffSets(ask, generated.Ask)
	denyAgentOnly, denyYAMLOnly, denyBoth := diffSets(deny, generated.Deny)
	trustedAgentOnly, trustedYAMLOnly, trustedBoth := diffSets(trusted, generated.TrustedWorkspaces)
	sandbox, sandboxScopes := combineSandbox(global, local, generated.Sandbox)
	sandboxAgentOnly, sandboxYAMLOnly, sandboxBoth := diffSets(sandbox.Entries(), generated.Sandbox.Entries())

	res := &AnalyzeResult{
		Global:        global,
		Local:         local,
		InAgentOnly:   RuleGroup{Allow: allowAgentOnly, Ask: askAgentOnly, Deny: denyAgentOnly, TrustedWorkspaces: trustedAgentOnly, Sandbox: sandboxAgentOnly},
		InYAMLOnly:    RuleGroup{Allow: allowYAMLOnly, Ask: askYAMLOnly, Deny: denyYAMLOnly, TrustedWorkspaces: trustedYAMLOnly, Sandbox: sandboxYAMLOnly},
		InBoth:        RuleGroup{Allow: allowBoth, Ask: askBoth, Deny: denyBoth, TrustedWorkspaces: trustedBoth, Sandbox: sandboxBoth},
		allowScopes:   allowScopes,
		askScopes:     askScopes,
		denyScopes:    denyScopes,
		trustedScopes: trustedScopes,
		sandboxScopes: sandboxScopes,
	}

	res.Conflicts = findConflicts([]modeRules{
		{"allow", allow, allowScopes, toSet(generated.Allow)},
		{"ask", ask, askScopes, toSet(generated.Ask)},
		{"deny", deny, denyScopes, toSet(generated.Deny)},
	})
	return res
}

// modeRules holds the agent and YAML rules for one of allow, ask or deny.
type modeRules struct {
	mode   string
	agent  []string
	scopes map[string]string
	yaml   map[string]bool
}

// findConflicts reports the agent rules that the YAML only has under other modes.
func findConflicts(modes []modeRules) []string {
	var conflicts []string
	for _, m := range modes {
		for _, r := range m.agent {
			if m.yaml[r] {
				continue
			}
			for _, other := range modes {
				if other.yaml[r] {
					conflicts = append(conflicts, fmt.Sprintf("%s (agent [%s]: %s, yaml: %s)", formatScopedItem(m.scopes, r), m.scopes[r], m.mode, other.mode))
				}
			}
		}
	}
	slices.Sort(conflicts)
	return conflicts
}

func combineScopedRules(global, local *ShowScopeEntry, get func(*ShowScopeEntry) []string) ([]string, map[string]string) {
	scopes := map[string]string{}
	var combined []string
	add := func(label string, entry *ShowScopeEntry) {
		if entry == nil {
			return
		}
		for _, r := range get(entry) {
			if prev, ok := scopes[r]; ok {
				if prev != label {
					scopes[r] = "both"
				}
				continue
			}
			scopes[r] = label
			combined = append(combined, r)
		}
	}
	add("global", global)
	add("local", local)
	return combined, scopes
}

func diffSets(agentRules, yamlRules []string) (agentOnly, yamlOnly, both []string) {
	agentSet := toSet(agentRules)
	yamlSet := toSet(yamlRules)
	for r := range agentSet {
		if yamlSet[r] {
			both = append(both, r)
		} else {
			agentOnly = append(agentOnly, r)
		}
	}
	for r := range yamlSet {
		if !agentSet[r] {
			yamlOnly = append(yamlOnly, r)
		}
	}
	slices.Sort(agentOnly)
	slices.Sort(yamlOnly)
	slices.Sort(both)
	return agentOnly, yamlOnly, both
}

// FormatText writes a human-readable two-way analysis to w.
func (r *AnalyzeResult) FormatText(w io.Writer, verbose bool) error {
	if err := writeScopeHeader(w, "global", r.Global); err != nil {
		return err
	}
	if err := writeScopeHeader(w, "local", r.Local); err != nil {
		return err
	}
	if r.Equal() && !verbose {
		msg := "permissions are in sync"
		if !r.anyTargetExists() {
			msg = "no permissions configured"
		}
		_, err := fmt.Fprintln(w, msg)
		return err
	}
	if err := r.writeRuleGroup(w, "in agent config, missing from yaml:", r.InAgentOnly, true); err != nil {
		return err
	}
	if err := r.writeRuleGroup(w, "in yaml, missing from agent config:", r.InYAMLOnly, false); err != nil {
		return err
	}
	if verbose {
		if err := r.writeRuleGroup(w, "in both:", r.InBoth, true); err != nil {
			return err
		}
	}
	if len(r.Conflicts) > 0 {
		if _, err := fmt.Fprintln(w, "\nconflicts:"); err != nil {
			return err
		}
		for _, c := range r.Conflicts {
			if _, err := fmt.Fprintf(w, "  ! %s\n", c); err != nil {
				return err
			}
		}
	}
	return nil
}

func (r *AnalyzeResult) anyTargetExists() bool {
	return (r.Global != nil && r.Global.Exists) || (r.Local != nil && r.Local.Exists)
}

func (r *AnalyzeResult) writeRuleGroup(w io.Writer, title string, g RuleGroup, scoped bool) error {
	if g.Empty() {
		return nil
	}
	if _, err := fmt.Fprintf(w, "\n%s\n", title); err != nil {
		return err
	}
	if err := writeSublist(w, "allow", g.Allow, r.allowScopes, scoped); err != nil {
		return err
	}
	if err := writeSublist(w, "ask", g.Ask, r.askScopes, scoped); err != nil {
		return err
	}
	if err := writeSublist(w, "deny", g.Deny, r.denyScopes, scoped); err != nil {
		return err
	}
	if err := writeSublist(w, "trustedWorkspaces", g.TrustedWorkspaces, r.trustedScopes, scoped); err != nil {
		return err
	}
	return writeSublist(w, "sandbox", g.Sandbox, r.sandboxScopes, scoped)
}

func writeSublist(w io.Writer, kind string, items []string, scopes map[string]string, scoped bool) error {
	if len(items) == 0 {
		return nil
	}
	if _, err := fmt.Fprintf(w, "  %s:\n", kind); err != nil {
		return err
	}
	for _, item := range items {
		line := item
		if scoped {
			line = formatScopedItem(scopes, item)
		}
		if _, err := fmt.Fprintf(w, "    %s\n", line); err != nil {
			return err
		}
	}
	return nil
}

func formatScopedItem(scopes map[string]string, item string) string {
	if scope, ok := scopes[item]; ok && scope != "" {
		return fmt.Sprintf("[%-6s] %s", scope, item)
	}
	return item
}

// FormatJSON writes the AnalyzeResult as indented JSON to w.
func (r *AnalyzeResult) FormatJSON(w io.Writer) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(r)
}

// FormatUnified writes a line-oriented unified diff of the existing vs generated
// permissions JSON objects.
func FormatUnified(w io.Writer, global, local *ShowScopeEntry, generated *AgentPermissions) error {
	allow, _ := combineScopedRules(global, local, func(e *ShowScopeEntry) []string { return e.Allow })
	deny, _ := combineScopedRules(global, local, func(e *ShowScopeEntry) []string { return e.Deny })
	ask, _ := combineScopedRules(global, local, func(e *ShowScopeEntry) []string { return e.Ask })
	trusted, _ := combineScopedRules(global, local, func(e *ShowScopeEntry) []string { return e.TrustedWorkspaces })
	sandbox, _ := combineSandbox(global, local, generated.Sandbox)
	exJSON, err := json.MarshalIndent(AgentPermissions{
		Allow:             dedupSorted(allow),
		Ask:               dedupSorted(ask),
		Deny:              dedupSorted(deny),
		TrustedWorkspaces: dedupSorted(trusted),
		Sandbox:           sandbox,
	}, "", "  ")
	if err != nil {
		return err
	}
	genJSON, err := json.MarshalIndent(generated, "", "  ")
	if err != nil {
		return err
	}
	exLines := strings.Split(string(exJSON), "\n")
	genLines := strings.Split(string(genJSON), "\n")
	if slices.Equal(exLines, genLines) {
		return nil
	}
	if _, err := fmt.Fprintf(w, "--- existing\n+++ generated\n"); err != nil {
		return err
	}
	for _, line := range diffLinesLCS(exLines, genLines) {
		if _, err := fmt.Fprintln(w, line); err != nil {
			return err
		}
	}
	return nil
}

func diffLinesLCS(a, b []string) []string {
	m, n := len(a), len(b)
	dp := make([][]int, m+1)
	for i := range dp {
		dp[i] = make([]int, n+1)
	}
	for i := m - 1; i >= 0; i-- {
		for j := n - 1; j >= 0; j-- {
			switch {
			case a[i] == b[j]:
				dp[i][j] = dp[i+1][j+1] + 1
			case dp[i+1][j] >= dp[i][j+1]:
				dp[i][j] = dp[i+1][j]
			default:
				dp[i][j] = dp[i][j+1]
			}
		}
	}
	var out []string
	i, j := 0, 0
	for i < m && j < n {
		switch {
		case a[i] == b[j]:
			out = append(out, " "+a[i])
			i++
			j++
		case dp[i+1][j] >= dp[i][j+1]:
			out = append(out, "-"+a[i])
			i++
		default:
			out = append(out, "+"+b[j])
			j++
		}
	}
	for i < m {
		out = append(out, "-"+a[i])
		i++
	}
	for j < n {
		out = append(out, "+"+b[j])
		j++
	}
	return out
}
