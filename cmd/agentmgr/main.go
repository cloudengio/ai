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

	"cloudeng.io/ai/agents/agentperms"
	"cloudeng.io/ai/agents/agentperms/agy"
	"cloudeng.io/ai/agents/agentperms/claude"
	"cloudeng.io/ai/agents/agentsessions"
	agysessions "cloudeng.io/ai/agents/agentsessions/agy"
	claudesessions "cloudeng.io/ai/agents/agentsessions/claude"
	"cloudeng.io/ai/cmd/agentmgr/internal/dashboard"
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
          - '<key-file> - path of the .json file to write the private key to, or - for stdout, eg. to pipe it to cloudeng-keychain write <item> -'
      - name: issuer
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

	for _, name := range agentperms.Names() {
		cli.Set(name, "permissions", "merge").MustRunner(permsRunner(name, rio, runMerge), &mergeFlags{})
		cli.Set(name, "permissions", "replace").MustRunner(permsRunner(name, rio, runReplace), &replaceFlags{})
		cli.Set(name, "permissions", "analyze").MustRunner(permsRunner(name, rio, runAnalyze), &analyzeFlags{})
		cli.Set(name, "permissions", "show").MustRunner(permsRunner(name, rio, runShow), &showFlags{})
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
	cli.Set("jwt", "issuer").MustRunner(func(ctx context.Context, fv any, args []string) error {
		return runDashboardJWTIssuer(ctx, fv.(*dashboardJWTIssuerFlags), args)
	}, &dashboardJWTIssuerFlags{})
	cli.Set("jwt", "issuer").MustSetPreHooks(configPrehook, withKeysPrehook)
	cli.Set("config", "show").MustSetPreHooks(configPrehook)
	return cli
}

// permsRunner returns a subcmd runner that creates the permissions agent
// registered under name and calls run with it.
func permsRunner[F any](name string, rio runnerIO, run func(context.Context, agentperms.Agent, F, []string, runnerIO) error) subcmd.Runner {
	return func(ctx context.Context, fv any, args []string) error {
		a, err := agentperms.New(ctx, name)
		if err != nil {
			return err
		}
		return run(ctx, a, fv.(F), args, rio)
	}
}

// registerAgents registers factories for the permissions agents and session
// collectors supported by agentmgr. It is called from main, rather than from
// init functions in the agent packages, so that only the agents listed here
// are linked into the binary. Agents and collectors are created when a
// command uses them.
func registerAgents() {
	agentperms.Register(claude.AgentName, claude.NewAgent)
	agentperms.Register(agy.AgentName, agy.NewAgent)
	agentsessions.Register(claudesessions.AgentName, claudesessions.NewCollector)
	agentsessions.Register(agysessions.AgentName, agysessions.NewCollector)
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

func resolveScopeTargets(a agentperms.Agent, sf ScopeFlags) (agentperms.ScopeTargets, error) {
	if sf.GlobalOnly && sf.LocalOnly {
		return agentperms.ScopeTargets{}, fmt.Errorf("--global-only and --local-only are mutually exclusive")
	}
	targets, err := a.ResolvePaths()
	if err != nil {
		return agentperms.ScopeTargets{}, err
	}
	if sf.GlobalTarget != "" {
		targets.GlobalPath = sf.GlobalTarget
	}
	if sf.LocalTarget != "" {
		targets.LocalPath = sf.LocalTarget
	}
	if sf.ClaudeState != "" && targets.StatePath != "" {
		// Only agents that use a state file (claude) honour --claude-json.
		targets.StatePath = sf.ClaudeState
	}
	return targets, nil
}

func loadAndTranslate(ctx context.Context, a agentperms.Agent, cf CommonFlags, files []string, warnOut io.Writer) (*agentperms.AgentPermissions, agentperms.ScopeTargets, error) {
	targets, err := resolveScopeTargets(a, cf.ScopeFlags)
	if err != nil {
		return nil, agentperms.ScopeTargets{}, err
	}
	policy, err := agentperms.ParseUnsupportedPolicy(cf.OnUnsupported)
	if err != nil {
		return nil, agentperms.ScopeTargets{}, err
	}
	vars, listVars, err := parseVars(cf.Vars.Values, cf.ListVars.Values)
	if err != nil {
		return nil, agentperms.ScopeTargets{}, err
	}
	var builtin []byte
	if !cf.NoBuiltinRules {
		builtin = builtinYAML
	}
	cfg, err := agentperms.Load(ctx, files, agentperms.LoadOptions{
		ExpandEnv:   cf.ExpandEnv,
		Vars:        vars,
		ListVars:    listVars,
		BuiltinYAML: builtin,
	})
	if err != nil {
		return nil, agentperms.ScopeTargets{}, err
	}
	ir, err := agentperms.ExtractIR(cfg)
	if err != nil {
		return nil, agentperms.ScopeTargets{}, err
	}
	generated, err := a.Translate(ir, policy, warnOut)
	if err != nil {
		return nil, agentperms.ScopeTargets{}, err
	}
	return generated, targets, nil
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

func runMerge(ctx context.Context, a agentperms.Agent, fv *mergeFlags, args []string, rio runnerIO) error {
	cp, err := agentperms.ParseConflictPolicy(fv.ConflictPolicy)
	if err != nil {
		return err
	}
	generated, targets, err := loadAndTranslate(ctx, a, fv.CommonFlags, args, rio.stderr)
	if err != nil {
		return err
	}
	return a.Merge(targets, generated, agentperms.ApplyOptions{
		GlobalOnly:     fv.GlobalOnly,
		LocalOnly:      fv.LocalOnly,
		DryRun:         fv.DryRun,
		Backup:         fv.Backup,
		ConflictPolicy: cp,
		Stdout:         rio.stdout,
		WarnOut:        rio.stderr,
	})
}

func runReplace(ctx context.Context, a agentperms.Agent, fv *replaceFlags, args []string, rio runnerIO) error {
	generated, targets, err := loadAndTranslate(ctx, a, fv.CommonFlags, args, rio.stderr)
	if err != nil {
		return err
	}
	return a.Replace(targets, generated, agentperms.ApplyOptions{
		GlobalOnly: fv.GlobalOnly,
		LocalOnly:  fv.LocalOnly,
		DryRun:     fv.DryRun,
		Backup:     fv.Backup,
		ClearAsk:   fv.ClearAsk,
		Stdout:     rio.stdout,
		WarnOut:    rio.stderr,
	})
}

func loadShowScopes(a agentperms.Agent, sf ScopeFlags, targets agentperms.ScopeTargets) (globalEntry, localEntry *agentperms.ShowScopeEntry, err error) {
	if !sf.LocalOnly {
		globalEntry, err = a.LoadScope(targets.GlobalPath, targets.StatePath)
		if err != nil {
			return nil, nil, err
		}
	}
	if !sf.GlobalOnly {
		localEntry, err = a.LoadScope(targets.LocalPath, "")
		if err != nil {
			return nil, nil, err
		}
	}
	return globalEntry, localEntry, nil
}

func runAnalyze(ctx context.Context, a agentperms.Agent, fv *analyzeFlags, args []string, rio runnerIO) error {
	generated, targets, err := loadAndTranslate(ctx, a, fv.CommonFlags, args, rio.stderr)
	if err != nil {
		return err
	}
	globalEntry, localEntry, err := loadShowScopes(a, fv.ScopeFlags, targets)
	if err != nil {
		return err
	}
	res := agentperms.AnalyzeScopes(globalEntry, localEntry, generated)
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
		if err := agentperms.FormatUnified(rio.stdout, globalEntry, localEntry, generated); err != nil {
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

func runShow(ctx context.Context, a agentperms.Agent, fv *showFlags, args []string, rio runnerIO) error {
	if fv.Installed {
		if len(args) > 0 {
			return fmt.Errorf("--installed does not accept YAML file arguments")
		}
		targets, err := resolveScopeTargets(a, fv.ScopeFlags)
		if err != nil {
			return err
		}
		globalEntry, localEntry, err := loadShowScopes(a, fv.ScopeFlags, targets)
		if err != nil {
			return err
		}
		res := &agentperms.ShowResult{Global: globalEntry, Local: localEntry}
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
	generated, _, err := loadAndTranslate(ctx, a, fv.CommonFlags, args, rio.stderr)
	if err != nil {
		return err
	}
	switch fv.Format {
	case "text":
		return agentperms.FormatGeneratedText(rio.stdout, generated)
	case "json":
		return a.FormatGeneratedJSON(rio.stdout, generated)
	default:
		return fmt.Errorf("invalid --format %q: expected text or json", fv.Format)
	}
}

func main() {
	ctx, cancel := context.WithCancelCause(context.Background())
	cmdutil.HandleSignals(func() { cancel(cmdutil.ErrInterrupt) }, os.Interrupt)
	registerAgents()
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
