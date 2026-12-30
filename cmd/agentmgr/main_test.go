// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cloudeng.io/cmdutil/subcmd"
)

func init() {
	// main registers the supported agents before building the CLI; do the
	// same for tests that call buildCLI directly.
	registerAgents()
}

func TestCLIWorkflow(t *testing.T) {
	dir := t.TempDir()
	yamlPath := filepath.Join(dir, "perms.yaml")
	targetPath := filepath.Join(dir, "settings.json")

	spec := `
deny:
  - name: no-push
    match: '^git\s+push\b'
allow:
  - name: git-status
    match: '^git\s+status$'
    permissions:
      - read_glob('/repo/**')
`
	if err := os.WriteFile(yamlPath, []byte(spec), 0o600); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	cli := buildCLI(runnerIO{stdout: &stdout, stderr: &stderr})

	// 1. Analyze against missing file -> drift.
	err := cli.DispatchWithArgs(t.Context(), "agentmgr",
		"claude", "permissions", "analyze", "--no-builtin-rules", "--local-only", "--local-target", targetPath, yamlPath)
	if !errors.Is(err, errDrift) {
		t.Fatalf("expected errDrift, got %v (stderr: %s)", err, stderr.String())
	}
	if !strings.Contains(stdout.String(), "in yaml, missing from agent config:") || !strings.Contains(stdout.String(), "Bash(git status)") {
		t.Errorf("expected missing-from-agent rule in analyze output, got:\n%s", stdout.String())
	}

	// 2. Replace to create the file.
	stdout.Reset()
	stderr.Reset()
	if err := cli.DispatchWithArgs(t.Context(), "agentmgr",
		"claude", "permissions", "replace", "--no-builtin-rules", "--local-only", "--local-target", targetPath, yamlPath); err != nil {
		t.Fatalf("replace failed: %v (stderr: %s)", err, stderr.String())
	}

	// 3. Analyze again -> in sync.
	stdout.Reset()
	stderr.Reset()
	if err := cli.DispatchWithArgs(t.Context(), "agentmgr",
		"claude", "permissions", "analyze", "--no-builtin-rules", "--local-only", "--local-target", targetPath, yamlPath); err != nil {
		t.Fatalf("analyze expected in sync, got: %v", err)
	}
	if !strings.Contains(stdout.String(), "permissions are in sync") {
		t.Errorf("expected in-sync message, got: %q", stdout.String())
	}

	// 4. agy dry-run merge.
	agyTarget := filepath.Join(dir, "agy.json")
	if err := os.WriteFile(agyTarget, []byte(`{"sandbox":{"enabled":true}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	if err := cli.DispatchWithArgs(t.Context(), "agentmgr",
		"agy", "permissions", "merge", "--no-builtin-rules", "--dry-run", "--local-only", "--local-target", agyTarget, yamlPath); err != nil {
		t.Fatalf("agy merge failed: %v", err)
	}
	if !strings.Contains(stdout.String(), `"command(regex:git\\s+status\\z)"`) || !strings.Contains(stdout.String(), `"sandbox"`) {
		t.Errorf("unexpected agy dry-run output:\n%s", stdout.String())
	}
}

func TestCLIShow(t *testing.T) {
	dir := t.TempDir()
	globalPath := filepath.Join(dir, "global.json")
	localPath := filepath.Join(dir, "local.json")

	if err := os.WriteFile(globalPath, []byte(`{"permissions":{"allow":["Bash(git status)"]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(localPath, []byte(`{"permissions":{"allow":["Bash(go test *)"]}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	newCLI := func() *subcmd.CommandSetYAML {
		stdout.Reset()
		stderr.Reset()
		return buildCLI(runnerIO{stdout: &stdout, stderr: &stderr})
	}

	claudeJSON := filepath.Join(dir, "claude.json")

	// Installed: both global and local.
	if err := newCLI().DispatchWithArgs(t.Context(), "agentmgr",
		"claude", "permissions", "show", "--installed", "--global-target", globalPath, "--local-target", localPath, "--claude-json", claudeJSON); err != nil {
		t.Fatalf("show --installed failed: %v", err)
	}
	if !strings.Contains(stdout.String(), "[global]") || !strings.Contains(stdout.String(), "[local ]") {
		t.Errorf("expected both global and local tags in output:\n%s", stdout.String())
	}

	// Installed: global only.
	if err := newCLI().DispatchWithArgs(t.Context(), "agentmgr",
		"claude", "permissions", "show", "--installed", "--global-only", "--global-target", globalPath, "--local-target", localPath, "--claude-json", claudeJSON); err != nil {
		t.Fatalf("show --installed --global-only failed: %v", err)
	}
	if !strings.Contains(stdout.String(), "[global]") || strings.Contains(stdout.String(), "[local") {
		t.Errorf("expected only global in output:\n%s", stdout.String())
	}

	// Installed: local only (JSON).
	if err := newCLI().DispatchWithArgs(t.Context(), "agentmgr",
		"claude", "permissions", "show", "--installed", "--local-only", "--format", "json", "--global-target", globalPath, "--local-target", localPath); err != nil {
		t.Fatalf("show --installed --local-only failed: %v", err)
	}
	if strings.Contains(stdout.String(), `"global"`) || !strings.Contains(stdout.String(), `"local"`) {
		t.Errorf("expected only local in json output:\n%s", stdout.String())
	}

	// Mutually exclusive flags.
	if err := newCLI().DispatchWithArgs(t.Context(), "agentmgr",
		"claude", "permissions", "show", "--installed", "--global-only", "--local-only"); err == nil {
		t.Fatal("expected error when both --global-only and --local-only are set")
	}
}

func TestCLIShowYAML(t *testing.T) {
	dir := t.TempDir()
	yamlPath := filepath.Join(dir, "perms.yaml")
	if err := os.WriteFile(yamlPath, []byte("allow:\n  - match: '^git\\s+status$'\ndeny:\n  - match: '^git\\s+push\\b'\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	newCLI := func() *subcmd.CommandSetYAML {
		stdout.Reset()
		stderr.Reset()
		return buildCLI(runnerIO{stdout: &stdout, stderr: &stderr})
	}
	if err := newCLI().DispatchWithArgs(t.Context(), "agentmgr",
		"claude", "permissions", "show", "--no-builtin-rules", yamlPath); err != nil {
		t.Fatalf("show yaml failed: %v", err)
	}
	if !strings.Contains(stdout.String(), "Bash(git status)") || !strings.Contains(stdout.String(), "Bash(git push *)") {
		t.Errorf("expected translated claude rules in show output:\n%s", stdout.String())
	}
	if err := newCLI().DispatchWithArgs(t.Context(), "agentmgr",
		"agy", "permissions", "show", "--no-builtin-rules", "--format", "json", yamlPath); err != nil {
		t.Fatalf("agy show yaml json failed: %v", err)
	}
	if !strings.Contains(stdout.String(), `"command(regex:git\\s+status\\z)"`) {
		t.Errorf("expected translated agy json in show output:\n%s", stdout.String())
	}
}

func TestCLIAnalyzeEmptyYAMLAndRepoRoot(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "sub")
	if err := os.MkdirAll(filepath.Join(root, ".git"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(sub, 0o750); err != nil {
		t.Fatal(err)
	}
	emptyYAML := filepath.Join(sub, "claude.yml")
	if err := os.WriteFile(emptyYAML, []byte("# empty\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	newCLI := func() *subcmd.CommandSetYAML {
		stdout.Reset()
		stderr.Reset()
		return buildCLI(runnerIO{stdout: &stdout, stderr: &stderr})
	}

	// Empty YAML vs missing explicit target should not claim "permissions are in sync".
	missingTarget := filepath.Join(sub, "missing.json")
	if err := newCLI().DispatchWithArgs(t.Context(), "agentmgr",
		"claude", "permissions", "analyze", "--no-builtin-rules", "--local-only", "--local-target", missingTarget, emptyYAML); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.Contains(stdout.String(), "permissions are in sync") {
		t.Errorf("should not claim in sync for missing target, got:\n%s", stdout.String())
	}
	if !strings.Contains(stdout.String(), "(not found)") {
		t.Errorf("expected (not found) in output, got:\n%s", stdout.String())
	}

	// Empty YAML from a subdirectory should find .claude/settings.local.json at repo root.
	claudeDir := filepath.Join(root, ".claude")
	if err := os.MkdirAll(claudeDir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(claudeDir, "settings.local.json"),
		[]byte(`{"permissions":{"allow":["Bash(git status)"]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(sub)
	missingGlobal := filepath.Join(root, "missing-global.json")
	claudeJSON := filepath.Join(root, "missing-claude.json")
	err := newCLI().DispatchWithArgs(t.Context(), "agentmgr",
		"claude", "permissions", "analyze", "--no-builtin-rules", "--global-target", missingGlobal, "--claude-json", claudeJSON, emptyYAML)
	if !errors.Is(err, errDrift) {
		t.Fatalf("expected errDrift, got %v (stdout: %s)", err, stdout.String())
	}
	if !strings.Contains(stdout.String(), "in agent config, missing from yaml:") || !strings.Contains(stdout.String(), "[local ] Bash(git status)") {
		t.Errorf("expected agent-only local rule in output, got:\n%s", stdout.String())
	}
}

func TestCLIBothGlobalAndLocal(t *testing.T) {
	dir := t.TempDir()
	globalPath := filepath.Join(dir, "global.json")
	localPath := filepath.Join(dir, "local.json")
	yamlPath := filepath.Join(dir, "perms.yaml")

	if err := os.WriteFile(globalPath, []byte(`{"permissions":{"allow":["Bash(git status)"]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(localPath, []byte(`{"permissions":{"allow":["Bash(ls *)"]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(yamlPath, []byte("allow:\n  - match: '^git\\s+status$'\n  - match: '^go\\s+test(\\s+.*)?$'\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	newCLI := func() *subcmd.CommandSetYAML {
		stdout.Reset()
		stderr.Reset()
		return buildCLI(runnerIO{stdout: &stdout, stderr: &stderr})
	}

	// Analyze sees git status in global, ls * in local, and go test * missing.
	claudeJSON := filepath.Join(dir, "missing-claude.json")
	err := newCLI().DispatchWithArgs(t.Context(), "agentmgr",
		"claude", "permissions", "analyze", "--no-builtin-rules", "--verbose", "--global-target", globalPath, "--local-target", localPath, "--claude-json", claudeJSON, yamlPath)
	if !errors.Is(err, errDrift) {
		t.Fatalf("expected errDrift, got %v", err)
	}
	out := stdout.String()
	for _, want := range []string{
		"in agent config, missing from yaml:",
		"[local ] Bash(ls *)",
		"in yaml, missing from agent config:",
		"Bash(go test *)",
		"in both:",
		"[global] Bash(git status)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("expected %q in analyze output:\n%s", want, out)
		}
	}

	// Merge avoids duplicating global Bash(git status) into local.
	if err := newCLI().DispatchWithArgs(t.Context(), "agentmgr",
		"claude", "permissions", "merge", "--no-builtin-rules", "--dry-run", "--global-target", globalPath, "--local-target", localPath, yamlPath); err != nil {
		t.Fatalf("merge failed: %v", err)
	}
	if strings.Contains(stdout.String(), "Bash(git status)") {
		t.Errorf("expected global rule not to be duplicated in local:\n%s", stdout.String())
	}
	if !strings.Contains(stdout.String(), "Bash(go test *)") || !strings.Contains(stdout.String(), "Bash(ls *)") {
		t.Errorf("expected merged local rules in output:\n%s", stdout.String())
	}
}

func TestCLIVarList(t *testing.T) {
	dir := t.TempDir()
	yamlPath := filepath.Join(dir, "perms.yaml")
	targetPath := filepath.Join(dir, "settings.json")

	if err := os.WriteFile(yamlPath, []byte("allow:\n  - match: '^git\\s+status$'\n    permissions:\n      - read_glob(${DIRS})\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	cli := buildCLI(runnerIO{stdout: &stdout, stderr: &stderr})
	if err := cli.DispatchWithArgs(t.Context(), "agentmgr",
		"claude", "permissions", "replace", "--no-builtin-rules", "--dry-run", "--local-only", "--local-target", targetPath,
		"--var-list", "DIRS=/one/**,/two/**", yamlPath); err != nil {
		t.Fatalf("replace with --var-list failed: %v", err)
	}
	out := stdout.String()
	if !strings.Contains(out, `"Read(//one/**)"`) || !strings.Contains(out, `"Read(//two/**)"`) {
		t.Errorf("expected expanded list rules in output:\n%s", out)
	}
}

func TestCLIClaudeTrustedWorkspace(t *testing.T) {
	dir := t.TempDir()
	yamlPath := filepath.Join(dir, "perms.yaml")
	localPath := filepath.Join(dir, "settings.local.json")
	globalPath := filepath.Join(dir, "settings.json")
	claudeJSON := filepath.Join(dir, "claude.json")

	if err := os.WriteFile(yamlPath, []byte("allow:\n  - match: '^git\\s+status$'\n    permissions:\n      - trusted_workspace('/repo/one/**')\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	newCLI := func() *subcmd.CommandSetYAML {
		stdout.Reset()
		stderr.Reset()
		return buildCLI(runnerIO{stdout: &stdout, stderr: &stderr})
	}

	if err := newCLI().DispatchWithArgs(t.Context(), "agentmgr",
		"claude", "permissions", "merge", "--no-builtin-rules", "--global-target", globalPath, "--local-target", localPath, "--claude-json", claudeJSON, yamlPath); err != nil {
		t.Fatalf("merge failed: %v", err)
	}
	raw, err := os.ReadFile(claudeJSON)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"/repo/one"`) || !strings.Contains(string(raw), `"hasTrustDialogAccepted": true`) {
		t.Errorf("expected hasTrustDialogAccepted in ~/.claude.json, got:\n%s", string(raw))
	}

	// Analyze should now report in sync.
	if err := newCLI().DispatchWithArgs(t.Context(), "agentmgr",
		"claude", "permissions", "analyze", "--no-builtin-rules", "--global-target", globalPath, "--local-target", localPath, "--claude-json", claudeJSON, yamlPath); err != nil {
		t.Fatalf("analyze expected in sync, got: %v\n%s", err, stdout.String())
	}
}

func TestCLIBuiltinRules(t *testing.T) {
	dir := t.TempDir()
	yamlPath := filepath.Join(dir, "extra.yaml")
	if err := os.WriteFile(yamlPath, []byte("allow:\n  - match: '^git\\b'\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	newCLI := func() *subcmd.CommandSetYAML {
		stdout.Reset()
		stderr.Reset()
		return buildCLI(runnerIO{stdout: &stdout, stderr: &stderr})
	}

	// Default includes builtin.yaml + extra.yaml.
	if err := newCLI().DispatchWithArgs(t.Context(), "agentmgr",
		"claude", "permissions", "show", yamlPath); err != nil {
		t.Fatalf("show failed: %v", err)
	}
	if !strings.Contains(stdout.String(), "Bash(rm -rf *)") || !strings.Contains(stdout.String(), "Bash(git *)") {
		t.Errorf("expected both builtin and extra rules, got:\n%s", stdout.String())
	}

	// --no-builtin-rules excludes builtin.yaml.
	if err := newCLI().DispatchWithArgs(t.Context(), "agentmgr",
		"claude", "permissions", "show", "--no-builtin-rules", yamlPath); err != nil {
		t.Fatalf("show --no-builtin-rules failed: %v", err)
	}
	if strings.Contains(stdout.String(), "Bash(rm -rf *)") || !strings.Contains(stdout.String(), "Bash(git *)") {
		t.Errorf("expected only extra rules with --no-builtin-rules, got:\n%s", stdout.String())
	}
}

func TestCLISandbox(t *testing.T) {
	dir := t.TempDir()
	yamlPath := filepath.Join(dir, "sandbox.yaml")
	local := filepath.Join(dir, "local.json")
	if err := os.WriteFile(yamlPath, []byte("sandbox:\n  claude:\n    enabled: true\n  agy:\n    enabled: true\n    allow_non_workspace_access: false\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, agent := range []string{"claude", "agy"} {
		for _, op := range []string{"merge", "replace"} {
			if err := os.WriteFile(local, []byte(`{"sandbox":{"enabled":false},"enableTerminalSandbox":false}`), 0o600); err != nil {
				t.Fatal(err)
			}
			run := func(op string) error {
				var out bytes.Buffer
				return buildCLI(runnerIO{stdout: &out, stderr: &out}).DispatchWithArgs(t.Context(), "agentmgr",
					agent, "permissions", op, "--no-builtin-rules", "--local-only", "--local-target", local, yamlPath)
			}
			if err := run("analyze"); !errors.Is(err, errDrift) {
				t.Errorf("%s: expected errDrift before %s, got %v", agent, op, err)
			}
			if err := run(op); err != nil {
				t.Errorf("%s: %s: %v", agent, op, err)
			}
			if err := run("analyze"); err != nil {
				t.Errorf("%s: expected in sync after %s, got %v", agent, op, err)
			}
		}
	}
}

// useTestHome sets HOME to a new temporary directory for the duration of
// the test. Session collectors are created when a command runs, so they use
// the test's HOME.
func useTestHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	return home
}

func TestCLISessions(t *testing.T) {
	home := useTestHome(t)

	claudeDir := filepath.Join(home, ".claude")
	if err := os.MkdirAll(filepath.Join(claudeDir, "sessions"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(claudeDir, "history.jsonl"),
		[]byte(`{"display":"check dashboard","timestamp":1766000000000,"project":"/tmp/demo","sessionId":"cli-1"}`+"\n"),
		0o600); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	newCLI := func() *subcmd.CommandSetYAML {
		stdout.Reset()
		stderr.Reset()
		return buildCLI(runnerIO{stdout: &stdout, stderr: &stderr})
	}

	// Default excludes ended sessions.
	if err := newCLI().DispatchWithArgs(t.Context(), "agentmgr", "sessions", "--format", "json"); err != nil {
		t.Fatalf("sessions --format json failed: %v", err)
	}
	if strings.Contains(stdout.String(), `"lastPrompt": "check dashboard"`) {
		t.Errorf("expected ended session excluded by default, got:\n%s", stdout.String())
	}

	// --show-ended includes ended sessions.
	if err := newCLI().DispatchWithArgs(t.Context(), "agentmgr", "sessions", "--show-ended", "--format", "json"); err != nil {
		t.Fatalf("sessions --show-ended --format json failed: %v", err)
	}
	if !strings.Contains(stdout.String(), `"lastPrompt": "check dashboard"`) {
		t.Errorf("expected prompt in JSON output with --show-ended, got:\n%s", stdout.String())
	}

	// --ended interval implies --show-ended and filters by ended date.
	// 1766000000000 ms is 2025-12-17T19:33:20Z.
	if err := newCLI().DispatchWithArgs(t.Context(), "agentmgr", "sessions", "--ended", "2025-12-17..2025-12-18", "--started", "2025-12-17..2025-12-18", "--format", "json"); err != nil {
		t.Fatalf("sessions --ended/--started failed: %v", err)
	}
	if !strings.Contains(stdout.String(), `"lastPrompt": "check dashboard"`) {
		t.Errorf("expected session matching --started/--ended, got:\n%s", stdout.String())
	}
	if err := newCLI().DispatchWithArgs(t.Context(), "agentmgr", "sessions", "--ended", "2026-01-01..2026-01-02", "--format", "json"); err != nil {
		t.Fatalf("sessions --ended out of range failed: %v", err)
	}
	if strings.Contains(stdout.String(), `"lastPrompt": "check dashboard"`) {
		t.Errorf("expected no session outside --ended range, got:\n%s", stdout.String())
	}

	// Text listing with --show-ended and comma-separated --agents.
	if err := newCLI().DispatchWithArgs(t.Context(), "agentmgr", "sessions", "--show-ended", "--agents", "claude,agy", "--width", "120"); err != nil {
		t.Fatalf("sessions text failed: %v", err)
	}
	if !strings.Contains(stdout.String(), "check dashboard") {
		t.Errorf("expected prompt in text output, got:\n%s", stdout.String())
	}
	if err := newCLI().DispatchWithArgs(t.Context(), "agentmgr", "sessions", "--show-ended", "--agents", "agy", "--format", "json"); err != nil {
		t.Fatalf("sessions --agents agy failed: %v", err)
	}
	if strings.Contains(stdout.String(), `"lastPrompt": "check dashboard"`) {
		t.Errorf("expected claude session excluded with --agents agy, got:\n%s", stdout.String())
	}
}

func TestCLIWebUIAndJWT(t *testing.T) {
	home := useTestHome(t)
	var stdout, stderr bytes.Buffer
	newCLI := func() *subcmd.CommandSetYAML {
		stdout.Reset()
		stderr.Reset()
		return buildCLI(runnerIO{stdout: &stdout, stderr: &stderr})
	}
	if err := newCLI().DispatchWithArgs(t.Context(), "agentmgr", "sessions", "--agents", "claude,bogus"); err == nil {
		t.Errorf("expected error for invalid --agents value")
	}
	if err := newCLI().DispatchWithArgs(t.Context(), "agentmgr", "sessions", "--agents", "claude", "--surface", "app"); err == nil || !strings.Contains(err.Error(), "cli, vscode") {
		t.Errorf("expected error for --surface not supported by --agents, got %v", err)
	}
	if err := newCLI().DispatchWithArgs(t.Context(), "agentmgr", "sessions", "--surface", " VSCode ", "--format", "json"); err != nil {
		t.Errorf("sessions --surface VSCode: %v", err)
	}

	// webui validation errors.
	if err := newCLI().DispatchWithArgs(t.Context(), "agentmgr", "webui", "--listen", "0.0.0.0:8088"); err == nil {
		t.Errorf("expected error for non-loopback --listen")
	}

	// jwt create requires a <key-file> or - argument.
	if err := newCLI().DispatchWithArgs(t.Context(), "agentmgr", "jwt", "create", "--key-user", "alice", "--key-id", "k1"); err == nil {
		t.Errorf("expected error when no <key-file> is given")
	}

	// jwt create defaults to post-quantum ML-DSA-44 without --algorithm.
	keyPath := filepath.Join(home, "jwt.json")
	if err := newCLI().DispatchWithArgs(t.Context(), "agentmgr", "jwt", "create", "--key-user", "alice", "--key-id", "k1", keyPath); err != nil {
		t.Fatalf("jwt create failed: %v", err)
	}
	rawKey, err := os.ReadFile(keyPath)
	if err != nil {
		t.Fatalf("expected created key file %s: %v", keyPath, err)
	}
	if !strings.Contains(string(rawKey), `"key_id":"k1"`) || !strings.Contains(string(rawKey), `"ML-DSA-44"`) {
		t.Errorf("unexpected key file contents:\n%s", string(rawKey))
	}

	// config describe must succeed even if the config file is invalid or missing.
	badCfg := filepath.Join(home, "bad.yaml")
	if err := os.WriteFile(badCfg, []byte("not: [valid: yaml"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := newCLI().DispatchWithArgs(t.Context(), "agentmgr", "--config="+badCfg, "config", "describe"); err != nil {
		t.Fatalf("config describe failed with bad config: %v", err)
	}
}
