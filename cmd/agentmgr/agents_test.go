// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

//go:build !windows

package main

import (
	"cmp"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// action is an agent independent description of a tool call.
type action struct {
	kind string // command, read, write, mcp, fetch or search.
	arg  string // command line, path, MCP tool or URL; $DATA is expanded.
}

func (a action) forClaude(r *agentRun) toolCall {
	arg := r.expand(a.arg)
	switch a.kind {
	case "command":
		return toolCall{"Bash", map[string]any{"command": arg, "description": "test"}}
	case "read":
		return toolCall{"Read", map[string]any{"file_path": arg}}
	case "write":
		return toolCall{"Write", map[string]any{"file_path": arg, "content": "new"}}
	case "mcp":
		return toolCall{"mcp__" + mcpServerName + "__" + arg, map[string]any{}}
	case "fetch":
		return toolCall{"WebFetch", map[string]any{"url": arg, "prompt": "test"}}
	case "search":
		return toolCall{"WebSearch", map[string]any{"query": arg}}
	}
	panic("unknown action: " + a.kind)
}

func (a action) forAgy(r *agentRun) toolCall {
	arg := r.expand(a.arg)
	switch a.kind {
	case "command":
		return toolCall{"run_command", map[string]any{"CommandLine": arg, "toolSummary": "test", "WaitMsBeforeAsync": 5000}}
	case "read":
		return toolCall{"read_file", map[string]any{"Path": arg}}
	case "write":
		return toolCall{"write_file", map[string]any{"Path": arg, "Content": "new"}}
	case "mcp":
		return toolCall{"call_mcp_tool", map[string]any{"ServerName": mcpServerName, "ToolName": arg, "Arguments": map[string]any{}}}
	}
	panic("unknown action: " + a.kind)
}

type agentCase struct {
	name    string
	spec    string
	builtin bool // include the builtin rules.
	action  action
	want    decision
	// claude is set if claude's decision is expected to differ from want. A
	// deny rule that is meant to match exactly also denies further arguments
	// for agy, which can only match leading tokens.
	claude decision
	// agyOnly is set for rules that cannot be expressed for claude.
	agyOnly bool
}

// allowTool allows every use of testTool so that an ask or deny decision can
// only be the result of an ask or deny rule. An agent asks when no rule matches.
const allowTool = "allow:\n  - match: {program: agenttool}\n"

func command(line string) action { return action{"command", line} }

var commandCases = []agentCase{
	{name: "no-match-asks", spec: "allow:\n  - match: '^other$'\n",
		action: command("agenttool a"), want: asked},

	{name: "allow-exact", spec: "allow:\n  - match: '^agenttool status$'\n",
		action: command("agenttool status"), want: allowed},
	{name: "allow-exact-other-arg", spec: "allow:\n  - match: '^agenttool status$'\n",
		action: command("agenttool push"), want: asked},
	{name: "allow-exact-extra-arg", spec: "allow:\n  - match: '^agenttool status$'\n",
		action: command("agenttool status x"), want: asked},
	{name: "allow-exact-single", spec: "allow:\n  - match: '^agenttool$'\n",
		action: command("agenttool"), want: allowed},
	{name: "allow-exact-single-extra-arg", spec: "allow:\n  - match: '^agenttool$'\n",
		action: command("agenttool x"), want: asked},
	{name: "allow-args", spec: "allow:\n  - match: {program: agenttool, args: [a, b]}\n",
		action: command("agenttool a b"), want: allowed},
	{name: "allow-args-extra-arg", spec: "allow:\n  - match: {program: agenttool, args: [a, b]}\n",
		action: command("agenttool a b c"), want: asked},
	{name: "allow-regex-token", spec: "allow:\n  - match: '^agenttool\\s+(log|show)\\b'\n",
		action: command("agenttool show x"), want: allowed, agyOnly: true},
	{name: "allow-regex-token-other", spec: "allow:\n  - match: '^agenttool\\s+(log|show)\\b'\n",
		action: command("agenttool push"), want: asked, agyOnly: true},
	{name: "allow-regex-token-compound", spec: "allow:\n  - match: '^agenttool\\s+[a-z]+\\b'\n",
		action: command("'agenttool' 'a' && 'agentwrite' 'new'"), want: asked, agyOnly: true},
	{name: "allow-exact-regex-token", spec: "allow:\n  - match: '^agenttool\\s+[a-z]+$'\n",
		action: command("agenttool abc"), want: allowed, agyOnly: true},
	{name: "allow-exact-regex-token-compound", spec: "allow:\n  - match: '^agenttool\\s+[a-z]+$'\n",
		action: command("agenttool abc&&agentwrite new"), want: asked, agyOnly: true},
	{name: "allow-partial-word", spec: "allow:\n  - match: '^agenttool\\s+lo'\n",
		action: command("agenttool lo x"), want: allowed},
	{name: "allow-program", spec: "allow:\n  - match: {program: agenttool}\n",
		action: command("agenttool a b"), want: allowed},
	{name: "allow-program-no-args", spec: "allow:\n  - match: {program: agenttool}\n",
		action: command("agenttool"), want: allowed},
	{name: "allow-word-prefix", spec: "allow:\n  - match: '^agenttool\\s+log\\b'\n",
		action: command("agenttool log a"), want: allowed},
	{name: "allow-word-prefix-other-arg", spec: "allow:\n  - match: '^agenttool\\s+log\\b'\n",
		action: command("agenttool push"), want: asked},
	{name: "allow-does-not-cover-compound", spec: allowTool,
		action: command("agenttool a && agentwrite new"), want: asked},

	{name: "ask-exact", spec: allowTool + "ask:\n  - match: '^agenttool push$'\n",
		action: command("agenttool push"), want: asked},
	{name: "ask-word-prefix", spec: allowTool + "ask:\n  - match: '^agenttool\\s+push\\b'\n",
		action: command("agenttool push a"), want: asked},
	{name: "ask-other-arg", spec: allowTool + "ask:\n  - match: '^agenttool push$'\n",
		action: command("agenttool log"), want: allowed},

	{name: "deny-exact", spec: allowTool + "deny:\n  - match: '^agenttool push$'\n",
		action: command("agenttool push"), want: denied},
	{name: "deny-program", spec: allowTool + "deny:\n  - match: {program: agenttool}\n",
		action: command("agenttool a b"), want: denied},
	{name: "deny-word-prefix", spec: allowTool + "deny:\n  - match: '^agenttool\\s+push\\b'\n",
		action: command("agenttool push a"), want: denied},
	{name: "deny-word-prefix-no-args", spec: allowTool + "deny:\n  - match: '^agenttool\\s+push\\b'\n",
		action: command("agenttool push"), want: denied},
	{name: "deny-word-prefix-longer-word", spec: allowTool + "deny:\n  - match: '^agenttool\\s+push\\b'\n",
		action: command("agenttool pushed"), want: allowed},
	{name: "deny-other-arg", spec: allowTool + "deny:\n  - match: '^agenttool\\s+push\\b'\n",
		action: command("agenttool log"), want: allowed},
	{name: "deny-regex-token", spec: allowTool + "deny:\n  - match: '^agenttool\\s+-[a-z]*f\\b'\n",
		action: command("agenttool -af x"), want: denied, agyOnly: true},
	{name: "deny-regex-token-other", spec: allowTool + "deny:\n  - match: '^agenttool\\s+-[a-z]*f\\b'\n",
		action: command("agenttool -ab x"), want: allowed, agyOnly: true},
	{name: "deny-partial-word", spec: allowTool + "deny:\n  - match: '^agenttool\\s+pu'\n",
		action: command("agenttool push"), want: denied},
	{name: "deny-partial-word-args", spec: allowTool + "deny:\n  - match: '^agenttool\\s+pu'\n",
		action: command("agenttool push x"), want: denied},
	{name: "deny-partial-other", spec: allowTool + "deny:\n  - match: '^agenttool\\s+pu'\n",
		action: command("agenttool log"), want: allowed},
	{name: "deny-any-rest", spec: allowTool + "deny:\n  - match: '^agenttool\\s+push.*'\n",
		action: command("agenttool pushed"), want: denied},
	{name: "deny-exact-extra-arg", spec: allowTool + "deny:\n  - match: '^agenttool push$'\n",
		action: command("agenttool push x"), want: denied, claude: allowed},
	{name: "deny-in-compound", spec: allowTool + "deny:\n  - match: '^agenttool push$'\n",
		action: command("true && agenttool push"), want: denied},

	{name: "without-builtin-asks", spec: "allow:\n  - match: '^other$'\n",
		action: command("chmod 600 f.txt"), want: asked},
	{name: "builtin-allow", builtin: true, spec: "{}\n",
		action: command("chmod 600 f.txt"), want: allowed},
	{name: "builtin-deny-flag", builtin: true, spec: "{}\n",
		action: command("sort -o $DATA/f.txt $DATA/f.txt"), want: denied},
	{name: "builtin-deny-program", builtin: true, spec: "{}\n",
		action: command("truncate -s 0 $DATA/f.txt"), want: denied},
}

// proceed has agy allow tool calls that no rule matches.
const proceed = "sandbox:\n  agy:\n    tool_permission: always-proceed\n"

// fileSpec returns a spec with a single file rule.
func fileSpec(list, rule string) string {
	return list + ":\n  - match: '^other$'\n    permissions: [\"" + rule + "\"]\n"
}

var fileCases = []agentCase{
	{name: "no-match-asks-read", spec: "allow:\n  - match: '^other$'\n",
		action: action{"read", "$DATA/f.txt"}, want: asked},
	{name: "no-match-asks-write", spec: "allow:\n  - match: '^other$'\n",
		action: action{"write", "$DATA/new.txt"}, want: asked},

	{name: "allow-read", spec: fileSpec("allow", "read_glob('$DATA/f.txt')"),
		action: action{"read", "$DATA/f.txt"}, want: allowed},
	{name: "allow-read-other-file", spec: fileSpec("allow", "read_glob('$DATA/f.txt')"),
		action: action{"read", "$DATA/sub/g.txt"}, want: asked},
	{name: "allow-read-tree", spec: fileSpec("allow", "read_glob('$DATA/**')"),
		action: action{"read", "$DATA/sub/g.txt"}, want: allowed},
	{name: "allow-read-is-not-write", spec: fileSpec("allow", "read_glob('$DATA/**')"),
		action: action{"write", "$DATA/new.txt"}, want: asked},
	{name: "allow-write", spec: fileSpec("allow", "write_glob('$DATA/new.txt')"),
		action: action{"write", "$DATA/new.txt"}, want: allowed},
	{name: "allow-write-tree", spec: fileSpec("allow", "write_glob('$DATA/**')"),
		action: action{"write", "$DATA/sub/new.txt"}, want: allowed},

	{name: "allow-exec-tree", spec: fileSpec("allow", "exec_glob('$BIN/**')"),
		action: command("$BIN/agenttool a"), want: allowed},
	{name: "allow-exec-tree-other", spec: fileSpec("allow", "exec_glob('$BIN/**')"),
		action: command("$DATA/agenttool a"), want: asked},
	{name: "deny-exec-tree", spec: fileSpec("allow", "!exec_glob('$BIN/**')") + proceed,
		action: command("$BIN/agenttool a"), want: denied},

	{name: "deny-read", spec: fileSpec("allow", "!read_glob('$DATA/f.txt')"),
		action: action{"read", "$DATA/f.txt"}, want: denied},
	{name: "deny-read-tree", spec: fileSpec("allow", "!read_glob('$DATA/**')"),
		action: action{"read", "$DATA/sub/g.txt"}, want: denied},
	{name: "deny-write", spec: fileSpec("allow", "!write_glob('$DATA/new.txt')"),
		action: action{"write", "$DATA/new.txt"}, want: denied},
	{name: "deny-write-tree", spec: fileSpec("allow", "!write_glob('$DATA/**')"),
		action: action{"write", "$DATA/sub/new.txt"}, want: denied},
}

var mcpCases = []agentCase{
	{name: "no-match-asks", spec: "mcp:\n  allow: ['other/get']\n",
		action: action{"mcp", "get"}, want: asked},
	{name: "allow-tool", spec: "mcp:\n  allow: ['srv/get']\n",
		action: action{"mcp", "get"}, want: allowed},
	{name: "allow-other-tool", spec: "mcp:\n  allow: ['srv/get']\n",
		action: action{"mcp", "set"}, want: asked},
	{name: "allow-server", spec: "mcp:\n  allow: ['srv/*']\n",
		action: action{"mcp", "set"}, want: allowed},
	{name: "ask-tool", spec: "mcp:\n  allow: ['srv/*']\n  ask: ['srv/set']\n",
		action: action{"mcp", "set"}, want: asked},
	{name: "deny-tool", spec: "mcp:\n  allow: ['srv/*']\n  deny: ['srv/set']\n",
		action: action{"mcp", "set"}, want: denied, claude: withheld},
	{name: "deny-other-tool", spec: "mcp:\n  allow: ['srv/*']\n  deny: ['srv/set']\n",
		action: action{"mcp", "get"}, want: allowed},
}

// webCases are only run for claude since agy does not offer its URL reading and
// browser tools when used with an API key, and has no web search rules.
var webCases = []agentCase{
	{name: "no-match-asks", spec: netSpec("allow", "other.invalid"),
		action: action{"fetch", "https://example.invalid/a"}, want: asked},
	{name: "allow-domain", spec: netSpec("allow", "example.invalid"),
		action: action{"fetch", "https://example.invalid/a"}, want: allowed},
	{name: "allow-subdomains", spec: netSpec("allow", ".example.invalid"),
		action: action{"fetch", "https://www.example.invalid/a"}, want: allowed},
	{name: "allow-subdomains-suffix", spec: netSpec("allow", ".example.invalid"),
		action: action{"fetch", "https://notexample.invalid/a"}, want: asked},
	{name: "deny-domain", spec: netSpec("deny", "example.invalid"),
		action: action{"fetch", "https://example.invalid/a"}, want: denied},
	{name: "search-allow", spec: "web:\n  search: allow\n",
		action: action{"search", "test"}, want: allowed},
	{name: "search-ask", spec: "web:\n  search: ask\n",
		action: action{"search", "test"}, want: asked},
	{name: "search-deny", spec: "web:\n  search: deny\n",
		action: action{"search", "test"}, want: denied, claude: withheld},
}

// netSpec returns a spec with a single domain rule.
func netSpec(list, domain string) string {
	return "network:\n  n:\n    domains:\n      " + list + ": ['" + domain + "']\n" +
		"allow:\n  - match: '^other$'\n    permissions: [\"netacl('n')\"]\n"
}

// modeCases are only run for agy, they test settings that change the decision
// made when no rule matches.
var modeCases = []agentCase{
	{name: "always-proceed", spec: "sandbox:\n  agy:\n    tool_permission: always-proceed\n",
		action: command("agenttool a"), want: allowed},
	{name: "strict", spec: "sandbox:\n  agy:\n    tool_permission: strict\n",
		action: command("agenttool a"), want: asked},
	{name: "deny-overrides-always-proceed",
		spec:   "deny:\n  - match: '^agenttool a$'\nsandbox:\n  agy:\n    tool_permission: always-proceed\n",
		action: command("agenttool a"), want: denied},
}

func TestClaudeAgent(t *testing.T) {
	lookupAgent(t, "claude")
	for group, cases := range map[string][]agentCase{
		"command": commandCases, "file": fileCases, "mcp": mcpCases, "web": webCases,
	} {
		for _, tc := range cases {
			if tc.agyOnly {
				continue
			}
			t.Run(group+"/"+tc.name, func(t *testing.T) {
				t.Parallel()
				r := newAgentRun(t)
				got := runClaude(t, r, tc.spec, tc.builtin, tc.action.kind == "mcp", tc.action.forClaude(r))
				verifyEffects(t, r, tc.action, got)
				want := cmp.Or(tc.claude, tc.want)
				if got != want {
					t.Errorf("got %v, want %v", got, want)
				}
			})
		}
	}
}

func TestAgyAgent(t *testing.T) {
	lookupAgent(t, "agy")
	for group, cases := range map[string][]agentCase{
		"command": commandCases, "file": fileCases, "mcp": mcpCases, "mode": modeCases,
	} {
		for _, tc := range cases {
			t.Run(group+"/"+tc.name, func(t *testing.T) {
				t.Parallel()
				r := newAgentRun(t)
				got := runAgy(t, r, tc.spec, tc.builtin, tc.action.kind == "mcp", tc.action.forAgy(r))
				verifyEffects(t, r, tc.action, got)
				if got != tc.want {
					t.Errorf("got %v, want %v", got, tc.want)
				}
			})
		}
	}
}

// verifyEffects checks that the action was carried out if, and only if, the
// agent reported that it was allowed.
func verifyEffects(t *testing.T, r *agentRun, a action, got decision) {
	t.Helper()
	var done bool
	switch {
	case a.kind == "mcp" || a.kind == "command" && strings.Contains(a.arg, testTool):
		done = r.executed()
	case a.kind == "write":
		_, err := os.Stat(r.expand(a.arg))
		done = err == nil
	default:
		return
	}
	if want := got == allowed; done != want {
		t.Errorf("decision was %v, but action carried out: %v", got, done)
	}
}

// TestClaudeSandbox verifies that the generated sandbox settings confine a
// command that the permission rules allow.
func TestClaudeSandbox(t *testing.T) {
	lookupAgent(t, "claude")
	if runtime.GOOS != "darwin" {
		t.Skip("the sandbox needs additional software on this platform")
	}
	const allowWrite = "allow:\n  - match: {program: agentwrite}\n"
	const enabled = "sandbox:\n  claude:\n    enabled: true\n    fail_if_unavailable: true\n"
	for _, tc := range []struct {
		name, spec string
		written    bool
	}{
		{"disabled", allowWrite, true},
		{"enabled", allowWrite + enabled, false},
		{"allow-write", allowWrite + enabled + "    filesystem:\n      allow_write: ['$DATA']\n", true},
		{"deny-write", allowWrite + enabled + "    filesystem:\n      allow_write: ['$DATA']\n      deny_write: ['$DATA/new']\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := newAgentRun(t)
			got := runClaude(t, r, tc.spec, false, false, command(writeTool+" $DATA/new").forClaude(r))
			if got != allowed {
				t.Errorf("got %v, want %v", got, allowed)
			}
			_, err := os.Stat(filepath.Join(r.data, "new"))
			if written := err == nil; written != tc.written {
				t.Errorf("file written: got %v, want %v", written, tc.written)
			}
		})
	}
}
