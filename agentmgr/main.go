// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package main

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"cloudeng.io/ai/agentmgr/internal/dashboard"
	"cloudeng.io/ai/agentmgr/internal/perms"
	"cloudeng.io/cmdutil"
	"cloudeng.io/cmdutil/cmdconfig"
	"cloudeng.io/cmdutil/flags"
	"cloudeng.io/cmdutil/subcmd"
)

//go:embed builtin.yaml
var builtinYAML []byte

const cmdSpec = `name: agentmgr
summary: Manage AI coding agent configurations
commands:
  - name: claude
    summary: Manage Claude Code configurations
    commands:
      - name: permissions
        summary: Manage Claude Code permissions from cmdutil/permissions YAML files
        commands:
          - name: merge
            summary: Merge generated permissions into an existing Claude settings file
            arguments:
              - ... - optional cmdutil/permissions YAML files
          - name: replace
            summary: Replace permissions in a Claude settings file
            arguments:
              - ... - optional cmdutil/permissions YAML files
          - name: analyze
            summary: Analyze differences between agent configs and cmdutil/permissions YAML files
            arguments:
              - ... - optional cmdutil/permissions YAML files
          - name: show
            summary: Show translated permissions from YAML files or installed agent permissions (--installed)
            arguments:
              - ... - optional cmdutil/permissions YAML files (required unless --installed is set)
  - name: agy
    summary: Manage Antigravity CLI (agy) configurations
    commands:
      - name: permissions
        summary: Manage agy permissions from cmdutil/permissions YAML files
        commands:
          - name: merge
            summary: Merge generated permissions into an existing agy settings file
            arguments:
              - ... - optional cmdutil/permissions YAML files
          - name: replace
            summary: Replace permissions in an agy settings file
            arguments:
              - ... - optional cmdutil/permissions YAML files
          - name: analyze
            summary: Analyze differences between agent configs and cmdutil/permissions YAML files
            arguments:
              - ... - optional cmdutil/permissions YAML files
          - name: show
            summary: Show translated permissions from YAML files or installed agent permissions (--installed)
            arguments:
              - ... - optional cmdutil/permissions YAML files (required unless --installed is set)
  - name: sessions
    summary: List active and recent Claude Code and Antigravity sessions
  - name: webui
    summary: Serve the authenticated local web dashboard
  - name: jwt
    summary: JSON Web Token (JWT) key and authentication commands
    commands:
      - name: create
        summary: Create a new JWT signing key pair (defaults to ML-DSA-44)
        arguments:
          - '[key-file] - optional path to write the private key JSON file (or use --keychain-item)'
      - name: issue
        summary: Run a one-shot HTTP/HTTPS server to issue a signed JWT cookie
  {{range subcmdExtension "config"}}{{.}}
  {{end}}
`

var errDrift = errors.New("permissions differ")

type ScopeFlags struct {
	GlobalOnly   bool   `subcmd:"global-only,false,operate only on the global config"`
	LocalOnly    bool   `subcmd:"local-only,false,operate only on the local config"`
	GlobalTarget string `subcmd:"global-target,,override path to global settings.json"`
	LocalTarget  string `subcmd:"local-target,,override path to local settings.json"`
	ClaudeState  string `subcmd:"claude-json,,override path to ~/.claude.json"`
}

type CommonFlags struct {
	ScopeFlags
	NoBuiltinRules bool            `subcmd:"no-builtin-rules,false,do not load the embedded builtin.yaml rules"`
	OnUnsupported  string          `subcmd:"on-unsupported,error,handling for unsupported rules: error|warn|ignore"`
	Vars           flags.Repeating `subcmd:"var,,repeatable KEY=VALUE overrides for YAML ${VAR} expansion"`
	ListVars       flags.Repeating `subcmd:"var-list,,repeatable KEY=V1;V2 (comma-separated) list overrides for unquoted ${VAR} in permission calls"`
	ExpandEnv      bool            `subcmd:"expand-env,false,expand ${VAR} from host environment"`
}

type WriteFlags struct {
	CommonFlags
	DryRun bool `subcmd:"dry-run,false,print resulting JSON to stdout without modifying the target file"`
	Backup bool `subcmd:"backup,false,create a .bak backup before modifying an existing file"`
}

type mergeFlags struct {
	WriteFlags
	ConflictPolicy string `subcmd:"conflict-policy,deny-wins,conflict handling: deny-wins|keep|error"`
}

type replaceFlags struct {
	WriteFlags
	ClearAsk bool `subcmd:"clear-ask,false,clear existing permissions.ask rules even if the YAML files have no ask rules to replace them"`
}

type analyzeFlags struct {
	CommonFlags
	Format  string `subcmd:"format,text,output format: text|json|unified"`
	Verbose bool   `subcmd:"verbose,false,include rules present in both agent and yaml"`
}

type showFlags struct {
	CommonFlags
	Installed bool   `subcmd:"installed,false,show installed permissions from agent config files instead of YAML files"`
	Format    string `subcmd:"format,text,output format: text|json"`
}

type runnerIO struct {
	stdout io.Writer
	stderr io.Writer
}

func defaultRunnerIO() runnerIO {
	return runnerIO{stdout: os.Stdout, stderr: os.Stderr}
}

type GlobalFlags struct {
	Config cmdconfig.FilesFlag `subcmd:"config,'config.yaml','YAML configuration file, searched in current directory, ~/Library/Application Support/agentmgr on macOS and ~/.config/agentmgr'"`
}

func buildCLI(rio runnerIO) *subcmd.CommandSetYAML {
	var gf GlobalFlags
	configCmds := cmdconfig.ConfigCommands[dashboard.Config]{Summary: "dashboard configuration options\n"}
	cli := subcmd.MustFromYAMLTemplate(cmdSpec, cmdconfig.ConfigExtension(configCmds))
	cli.MustAddExtensions()
	fs := subcmd.NewFlagSet().MustRegisterFlagStruct(&gf, nil, nil)
	cli.WithGlobalFlags(fs)

	configPrehook := newConfigPrehook(&gf)

	for _, agent := range []string{"claude", "agy"} {
		cli.Set(agent, "permissions", "merge").MustRunner(func(ctx context.Context, fv any, args []string) error {
			return runMerge(ctx, agent, fv.(*mergeFlags), args, rio)
		}, &mergeFlags{})
		cli.Set(agent, "permissions", "replace").MustRunner(func(ctx context.Context, fv any, args []string) error {
			return runReplace(ctx, agent, fv.(*replaceFlags), args, rio)
		}, &replaceFlags{})
		cli.Set(agent, "permissions", "analyze").MustRunner(func(ctx context.Context, fv any, args []string) error {
			return runAnalyze(ctx, agent, fv.(*analyzeFlags), args, rio)
		}, &analyzeFlags{})
		cli.Set(agent, "permissions", "show").MustRunner(func(ctx context.Context, fv any, args []string) error {
			return runShow(ctx, agent, fv.(*showFlags), args, rio)
		}, &showFlags{})
	}
	cli.Set("sessions").MustRunner(func(ctx context.Context, fv any, args []string) error {
		return runSessions(ctx, fv.(*sessionsFlags), args, rio)
	}, &sessionsFlags{})
	cli.Set("webui").MustRunner(func(ctx context.Context, fv any, args []string) error {
		return runWebUI(ctx, fv.(*webuiFlags), args, rio)
	}, &webuiFlags{})
	cli.Set("webui").MustSetPreHooks(configPrehook, withKeysPrehook)
	cli.Set("jwt", "create").MustRunner(func(ctx context.Context, fv any, args []string) error {
		return runDashboardJWTCreate(ctx, fv.(*dashboardJWTCreateFlags), args)
	}, &dashboardJWTCreateFlags{})
	cli.Set("jwt", "create").MustSetPreHooks(configPrehook)
	cli.Set("jwt", "issue").MustRunner(func(ctx context.Context, fv any, args []string) error {
		return runDashboardJWTIssuer(ctx, fv.(*dashboardJWTIssuerFlags), args)
	}, &dashboardJWTIssuerFlags{})
	cli.Set("jwt", "issue").MustSetPreHooks(configPrehook, withKeysPrehook)
	cli.Set("config", "show").MustSetPreHooks(configPrehook)
	return cli
}

func newConfigPrehook(gf *GlobalFlags) subcmd.PreHook {
	return func(ctx context.Context) (context.Context, string, subcmd.PostHook, error) {
		hook := cmdconfig.ConfigHook[dashboard.Config]{
			ID:       "withConfigPrehook",
			Files:    &gf.Config,
			Spec:     dashboard.ConfigSpec(),
			Required: false,
		}
		return hook.Run(ctx)
	}
}

func withKeysPrehook(ctx context.Context) (context.Context, string, subcmd.PostHook, error) {
	id := "withKeysPrehook"
	postHook := func(context.Context) (string, error) { return id, nil }
	cfg, _ := cmdutil.ContextValue[dashboard.Config](ctx)
	var err error
	ctx, err = dashboard.WithKeysContext(ctx, cfg)
	return ctx, id, postHook, err
}

func resolveScopePaths(agent string, sf ScopeFlags) (globalPath, localPath string, err error) {
	if sf.GlobalOnly && sf.LocalOnly {
		return "", "", fmt.Errorf("--global-only and --local-only are mutually exclusive")
	}
	globalPath, localPath, err = perms.ResolveGlobalAndLocalPaths(agent)
	if err != nil {
		return "", "", err
	}
	if sf.GlobalTarget != "" {
		globalPath = sf.GlobalTarget
	}
	if sf.LocalTarget != "" {
		localPath = sf.LocalTarget
	}
	return globalPath, localPath, nil
}

func loadAndTranslate(ctx context.Context, agent string, cf CommonFlags, files []string, warnOut io.Writer) (generated *perms.AgentPermissions, globalPath, localPath string, err error) {
	globalPath, localPath, err = resolveScopePaths(agent, cf.ScopeFlags)
	if err != nil {
		return nil, "", "", err
	}
	policy, err := perms.ParseUnsupportedPolicy(cf.OnUnsupported)
	if err != nil {
		return nil, "", "", err
	}
	vars, listVars, err := parseVars(cf.Vars.Values, cf.ListVars.Values)
	if err != nil {
		return nil, "", "", err
	}
	var builtin []byte
	if !cf.NoBuiltinRules {
		builtin = builtinYAML
	}
	cfg, err := perms.Load(ctx, files, perms.LoadOptions{
		ExpandEnv:   cf.ExpandEnv,
		Vars:        vars,
		ListVars:    listVars,
		BuiltinYAML: builtin,
	})
	if err != nil {
		return nil, "", "", err
	}
	ir, err := perms.ExtractIR(cfg)
	if err != nil {
		return nil, "", "", err
	}
	switch agent {
	case "claude":
		generated, err = perms.TranslateClaude(ir, policy, warnOut)
	case "agy":
		generated, err = perms.TranslateAgy(ir, policy, warnOut)
	default:
		return nil, "", "", fmt.Errorf("unknown agent %q", agent)
	}
	if err != nil {
		return nil, "", "", err
	}
	return generated, globalPath, localPath, nil
}

func parseVars(scalarVals, listVals []string) (map[string]string, map[string][]string, error) {
	vars := make(map[string]string, len(scalarVals))
	for _, kv := range scalarVals {
		k, v, ok := strings.Cut(kv, "=")
		if !ok || k == "" {
			return nil, nil, fmt.Errorf("invalid --var %q: expected KEY=VALUE", kv)
		}
		vars[k] = v
	}
	listVars := make(map[string][]string, len(listVals))
	for _, kv := range listVals {
		k, raw, ok := strings.Cut(kv, "=")
		if !ok || k == "" || raw == "" {
			return nil, nil, fmt.Errorf("invalid --var-list %q: expected KEY=V1,V2", kv)
		}
		if _, exists := vars[k]; exists {
			return nil, nil, fmt.Errorf("variable %q cannot be set in both --var and --var-list", k)
		}
		for _, item := range strings.Split(raw, ",") {
			if item == "" {
				return nil, nil, fmt.Errorf("invalid --var-list %q: empty list item", kv)
			}
			listVars[k] = append(listVars[k], item)
		}
	}
	return vars, listVars, nil
}

func resolveWriteDocs(sf ScopeFlags, globalPath, localPath string) (targetPath string, targetDoc, globalDoc *perms.SettingsDoc, err error) {
	if sf.GlobalOnly {
		doc, _, err := perms.LoadSettings(globalPath)
		return globalPath, doc, nil, err
	}
	targetDoc, _, err = perms.LoadSettings(localPath)
	if err != nil {
		return "", nil, nil, err
	}
	if !sf.LocalOnly {
		gDoc, exists, err := perms.LoadSettings(globalPath)
		if err != nil {
			return "", nil, nil, err
		}
		if exists {
			globalDoc = gDoc
		}
	}
	return localPath, targetDoc, globalDoc, nil
}

func runMerge(ctx context.Context, agent string, fv *mergeFlags, args []string, rio runnerIO) error {
	cp, err := perms.ParseConflictPolicy(fv.ConflictPolicy)
	if err != nil {
		return err
	}
	generated, globalPath, localPath, err := loadAndTranslate(ctx, agent, fv.CommonFlags, args, rio.stderr)
	if err != nil {
		return err
	}
	target, targetDoc, globalDoc, err := resolveWriteDocs(fv.ScopeFlags, globalPath, localPath)
	if err != nil {
		return err
	}
	if err := perms.MergeWithGlobal(targetDoc, globalDoc, generated, cp, rio.stderr); err != nil {
		return err
	}
	if agent == "agy" {
		if err := perms.MergeAgyTrusted(targetDoc, globalDoc, generated, cp, rio.stderr); err != nil {
			return err
		}
	}
	if err := perms.ApplySandbox(targetDoc, globalDoc, generated, false, cp, rio.stderr); err != nil {
		return err
	}
	if err := writeOrPrint(targetDoc, target, fv.DryRun, fv.Backup, rio.stdout); err != nil {
		return err
	}
	if agent == "claude" {
		return applyAndWriteClaudeState(fv.ScopeFlags, generated, false, cp, fv.DryRun, fv.Backup, rio)
	}
	return nil
}

func runReplace(ctx context.Context, agent string, fv *replaceFlags, args []string, rio runnerIO) error {
	generated, globalPath, localPath, err := loadAndTranslate(ctx, agent, fv.CommonFlags, args, rio.stderr)
	if err != nil {
		return err
	}
	target, targetDoc, globalDoc, err := resolveWriteDocs(fv.ScopeFlags, globalPath, localPath)
	if err != nil {
		return err
	}
	if err := perms.ReplaceWithGlobal(targetDoc, globalDoc, generated, fv.ClearAsk, rio.stderr); err != nil {
		return err
	}
	if agent == "agy" {
		if err := perms.ReplaceAgyTrusted(targetDoc, globalDoc, generated); err != nil {
			return err
		}
	}
	if err := perms.ApplySandbox(targetDoc, globalDoc, generated, true, perms.ConflictDenyWins, rio.stderr); err != nil {
		return err
	}
	if err := writeOrPrint(targetDoc, target, fv.DryRun, fv.Backup, rio.stdout); err != nil {
		return err
	}
	if agent == "claude" {
		return applyAndWriteClaudeState(fv.ScopeFlags, generated, true, perms.ConflictDenyWins, fv.DryRun, fv.Backup, rio)
	}
	return nil
}

func resolveClaudeState(sf ScopeFlags) (string, error) {
	if sf.ClaudeState != "" {
		return sf.ClaudeState, nil
	}
	return perms.ResolveClaudeStatePath()
}

func applyAndWriteClaudeState(sf ScopeFlags, generated *perms.AgentPermissions, replace bool, cp perms.ConflictPolicy, dryRun, backup bool, rio runnerIO) error {
	if len(generated.TrustedWorkspaces) == 0 && len(generated.UntrustedWorkspaces) == 0 {
		return nil
	}
	statePath, err := resolveClaudeState(sf)
	if err != nil {
		return err
	}
	claudeDoc, _, err := perms.LoadSettings(statePath)
	if err != nil {
		return err
	}
	if err := perms.ApplyClaudeTrusted(claudeDoc, generated, replace, cp, rio.stderr); err != nil {
		return err
	}
	return writeOrPrint(claudeDoc, statePath, dryRun, backup, rio.stdout)
}

func writeOrPrint(doc *perms.SettingsDoc, target string, dryRun, backup bool, out io.Writer) error {
	if dryRun {
		b, err := doc.MarshalIndent()
		if err != nil {
			return err
		}
		_, err = out.Write(b)
		return err
	}
	return doc.WriteAtomic(target, backup)
}

func loadShowScopes(agent string, sf ScopeFlags, globalPath, localPath string) (globalEntry, localEntry *perms.ShowScopeEntry, err error) {
	if !sf.LocalOnly {
		globalEntry, err = perms.LoadShowScope(agent, globalPath)
		if err != nil {
			return nil, nil, err
		}
		if agent == "claude" {
			statePath, err := resolveClaudeState(sf)
			if err != nil {
				return nil, nil, err
			}
			claudeDoc, stateExists, err := perms.LoadSettings(statePath)
			if err != nil {
				return nil, nil, err
			}
			if stateExists {
				trusted, err := claudeDoc.ExtractClaudeTrustedWorkspaces()
				if err != nil {
					return nil, nil, err
				}
				globalEntry.TrustedWorkspaces = trusted
			}
		}
	}
	if !sf.GlobalOnly {
		localEntry, err = perms.LoadShowScope(agent, localPath)
		if err != nil {
			return nil, nil, err
		}
	}
	return globalEntry, localEntry, nil
}

func runAnalyze(ctx context.Context, agent string, fv *analyzeFlags, args []string, rio runnerIO) error {
	generated, globalPath, localPath, err := loadAndTranslate(ctx, agent, fv.CommonFlags, args, rio.stderr)
	if err != nil {
		return err
	}
	globalEntry, localEntry, err := loadShowScopes(agent, fv.ScopeFlags, globalPath, localPath)
	if err != nil {
		return err
	}
	res := perms.AnalyzeScopes(globalEntry, localEntry, generated)
	switch fv.Format {
	case "text":
		if err := res.FormatText(rio.stdout, fv.Verbose); err != nil {
			return err
		}
	case "json":
		if err := res.FormatJSON(rio.stdout); err != nil {
			return err
		}
	case "unified":
		if err := perms.FormatUnified(rio.stdout, globalEntry, localEntry, generated); err != nil {
			return err
		}
	default:
		return fmt.Errorf("invalid --format %q: expected text, json, or unified", fv.Format)
	}
	if !res.Equal() {
		return errDrift
	}
	return nil
}

func runShow(ctx context.Context, agent string, fv *showFlags, args []string, rio runnerIO) error {
	if fv.Installed {
		if len(args) > 0 {
			return fmt.Errorf("--installed does not accept YAML file arguments")
		}
		globalPath, localPath, err := resolveScopePaths(agent, fv.ScopeFlags)
		if err != nil {
			return err
		}
		globalEntry, localEntry, err := loadShowScopes(agent, fv.ScopeFlags, globalPath, localPath)
		if err != nil {
			return err
		}
		res := &perms.ShowResult{Global: globalEntry, Local: localEntry}
		switch fv.Format {
		case "text":
			return res.FormatText(rio.stdout)
		case "json":
			return res.FormatJSON(rio.stdout)
		default:
			return fmt.Errorf("invalid --format %q: expected text or json", fv.Format)
		}
	}

	if len(args) == 0 && fv.NoBuiltinRules {
		return fmt.Errorf("at least one YAML file is required when --no-builtin-rules is set (or pass --installed)")
	}
	generated, _, _, err := loadAndTranslate(ctx, agent, fv.CommonFlags, args, rio.stderr)
	if err != nil {
		return err
	}
	switch fv.Format {
	case "text":
		return perms.FormatGeneratedText(rio.stdout, generated)
	case "json":
		return perms.FormatGeneratedJSON(rio.stdout, agent, generated)
	default:
		return fmt.Errorf("invalid --format %q: expected text or json", fv.Format)
	}
}

func main() {
	ctx, cancel := context.WithCancelCause(context.Background())
	cmdutil.HandleSignals(func() { cancel(cmdutil.ErrInterrupt) }, os.Interrupt)
	err := buildCLI(defaultRunnerIO()).Dispatch(ctx)
	if context.Cause(ctx) == cmdutil.ErrInterrupt {
		cmdutil.Exitf("%v", cmdutil.ErrInterrupt)
		return
	}
	if errors.Is(err, errDrift) {
		os.Exit(2)
	}
	if err != nil {
		cmdutil.Exitf("%v", err)
	}
}
