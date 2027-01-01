// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"time"

	"cloudeng.io/ai/cmd/gographer/internal/gographer"
	"cloudeng.io/cmdutil"
	"cloudeng.io/cmdutil/cmdconfig"
	"cloudeng.io/cmdutil/subcmd"
	"cloudeng.io/logging/ctxlog"
)

const cmdSpec = `name: gographer
summary: Manage gograph workspace manifests, builds, and MCP servers
commands:
  - name: manifest
    summary: Generate and inspect .gograph-workspace.yml manifests
    commands:
      - name: generate
        summary: Discover Go modules and generate .gograph-workspace.yml
      - name: show
        summary: Show the resolved workspace manifest members and scopes
  - name: build
    summary: Build gograph graphs for workspace members and the workspace overlay
    arguments:
      - ... - optional substring patterns selecting member paths or IDs
  - name: status
    summary: Show gograph workspace status
  - name: watch
    summary: Periodically refresh and rebuild the gograph workspace
    arguments:
      - ... - optional substring patterns selecting member paths or IDs
  - name: mcp
    summary: Exec gograph mcp for the current module or workspace (--workspace)
  {{range subcmdExtension "config"}}{{.}}
  {{end}}
`

type runnerIO struct {
	stdout io.Writer
	stderr io.Writer
}

func defaultRunnerIO() runnerIO {
	return runnerIO{stdout: os.Stdout, stderr: os.Stderr}
}

// GlobalFlags defines global flags shared across all gographer subcommands.
type GlobalFlags struct {
	Config cmdconfig.FilesFlag `subcmd:"config,'config.yaml','YAML configuration file, searched in current directory, ~/Library/Application Support/gographer on macOS and ~/.config/gographer'"`
}

type manifestGenerateFlags struct {
	Root   string `subcmd:"root,,override workspace_root from config"`
	DryRun bool   `subcmd:"dry-run,false,print generated manifest without writing files"`
	Stdout bool   `subcmd:"stdout,false,write generated manifest to stdout in addition to writing files"`
}

type manifestShowFlags struct {
	Root string `subcmd:"root,,override workspace_root from config"`
}

// BuildFlags defines flags for the build and watch subcommands.
type BuildFlags struct {
	Root            string        `subcmd:"root,,override workspace_root from config"`
	Concurrency     int           `subcmd:"concurrency,0,override build.concurrency from config"`
	Timeout         time.Duration `subcmd:"timeout,0s,override build.timeout from config"`
	NoOverlay       bool          `subcmd:"no-overlay,false,skip gograph workspace build and status"`
	RefreshManifest bool          `subcmd:"refresh-manifest,false,regenerate .gograph-workspace.yml before building"`
	DryRun          bool          `subcmd:"dry-run,false,print commands without running them"`
	Verbose         bool          `subcmd:"verbose,false,print each command before running it"`
	Timing          bool          `subcmd:"timing,false,print per-command execution timings"`
}

type statusFlags struct {
	Root    string `subcmd:"root,,override workspace_root from config"`
	Verbose bool   `subcmd:"verbose,false,print command before running it"`
}

type watchFlags struct {
	BuildFlags
	Interval time.Duration `subcmd:"interval,0s,override build.interval from config"`
}

type mcpFlags struct {
	Workspace bool `subcmd:"workspace,false,serve the cross-repository workspace overlay instead of the enclosing module"`
	DryRun    bool `subcmd:"dry-run,false,print the resolved root and exit"`
}

func buildCLI(rio runnerIO) *subcmd.CommandSetYAML {
	var gf GlobalFlags
	configCmds := cmdconfig.ConfigCommands[gographer.Config]{Summary: "gographer configuration options\n"}
	cli := subcmd.MustFromYAMLTemplate(cmdSpec, cmdconfig.ConfigExtension(configCmds))
	cli.MustAddExtensions()
	fs := subcmd.NewFlagSet().MustRegisterFlagStruct(&gf, nil, nil)
	cli.WithGlobalFlags(fs)

	configPrehook := newConfigPrehook(&gf)

	cli.Set("manifest", "generate").MustRunner(func(ctx context.Context, fv any, _ []string) error {
		return runManifestGenerate(ctx, fv.(*manifestGenerateFlags), rio)
	}, &manifestGenerateFlags{})
	cli.Set("manifest", "generate").MustSetPreHooks(configPrehook)

	cli.Set("manifest", "show").MustRunner(func(ctx context.Context, fv any, _ []string) error {
		return runManifestShow(ctx, fv.(*manifestShowFlags), rio)
	}, &manifestShowFlags{})
	cli.Set("manifest", "show").MustSetPreHooks(configPrehook)

	cli.Set("build").MustRunner(func(ctx context.Context, fv any, args []string) error {
		return runBuild(ctx, fv.(*BuildFlags), args, rio)
	}, &BuildFlags{})
	cli.Set("build").MustSetPreHooks(configPrehook)

	cli.Set("status").MustRunner(func(ctx context.Context, fv any, _ []string) error {
		return runStatus(ctx, fv.(*statusFlags), rio)
	}, &statusFlags{})
	cli.Set("status").MustSetPreHooks(configPrehook)

	cli.Set("watch").MustRunner(func(ctx context.Context, fv any, args []string) error {
		return runWatch(ctx, fv.(*watchFlags), args, rio)
	}, &watchFlags{})
	cli.Set("watch").MustSetPreHooks(configPrehook)

	cli.Set("mcp").MustRunner(func(ctx context.Context, fv any, _ []string) error {
		return runMCP(ctx, fv.(*mcpFlags), rio)
	}, &mcpFlags{})
	cli.Set("mcp").MustSetPreHooks(configPrehook)

	cli.Set("config", "show").MustSetPreHooks(configPrehook)
	return cli
}

func newConfigPrehook(gf *GlobalFlags) subcmd.PreHook {
	return func(ctx context.Context) (context.Context, string, subcmd.PostHook, error) {
		hook := cmdconfig.ConfigHook[gographer.Config]{
			ID:       "withConfigPrehook",
			Files:    &gf.Config,
			Spec:     gographer.ConfigSpec(),
			Required: false,
		}
		return hook.Run(ctx)
	}
}

func resolvedConfig(ctx context.Context, rootOverride string) (gographer.Config, error) {
	cfg, _ := cmdutil.ContextValue[gographer.Config](ctx)
	if rootOverride == "" && cfg.WorkspaceRoot == "" {
		if wd, err := os.Getwd(); err == nil {
			if found, err := gographer.FindWorkspaceRoot(wd, cfg.ManifestName); err == nil {
				rootOverride = found
			}
		}
	}
	return cfg.Resolved(rootOverride)
}

func runManifestGenerate(ctx context.Context, fv *manifestGenerateFlags, rio runnerIO) error {
	cfg, err := resolvedConfig(ctx, fv.Root)
	if err != nil {
		return err
	}
	m, data, err := gographer.GenerateAndWriteManifest(cfg, !fv.DryRun)
	if err != nil {
		return err
	}
	if fv.DryRun || fv.Stdout {
		if _, err := rio.stdout.Write(data); err != nil {
			return err
		}
	}
	if fv.DryRun {
		return nil
	}
	if cfg.MasterManifest != "" {
		_, _ = fmt.Fprintf(rio.stdout, "wrote %s\n", cfg.MasterManifest)
	}
	_, _ = fmt.Fprintf(rio.stdout, "installed %s (%d members)\n", cfg.ManifestPath(), len(m.Repositories))
	return nil
}

func runManifestShow(ctx context.Context, fv *manifestShowFlags, rio runnerIO) error {
	cfg, err := resolvedConfig(ctx, fv.Root)
	if err != nil {
		return err
	}
	m, err := gographer.LoadManifest(cfg.ManifestPath())
	if err != nil {
		return err
	}
	data, err := gographer.MarshalManifest(m)
	if err != nil {
		return err
	}
	_, err = rio.stdout.Write(data)
	return err
}

func runBuild(ctx context.Context, fv *BuildFlags, args []string, rio runnerIO) error {
	cfg, err := resolvedConfig(ctx, fv.Root)
	if err != nil {
		return err
	}
	var m *gographer.Manifest
	if fv.RefreshManifest {
		m, _, err = gographer.GenerateAndWriteManifest(cfg, !fv.DryRun)
		if err != nil {
			return err
		}
	} else {
		m, err = gographer.LoadManifest(cfg.ManifestPath())
		if err != nil {
			return err
		}
	}
	opts := gographer.BuildOptions{
		Patterns:    args,
		Concurrency: fv.Concurrency,
		NoOverlay:   fv.NoOverlay,
		DryRun:      fv.DryRun,
		Verbose:     fv.Verbose,
		Timing:      fv.Timing,
		Timeout:     fv.Timeout,
		Stdout:      rio.stdout,
		Stderr:      rio.stderr,
	}
	_, err = gographer.Build(ctx, cfg, m, opts)
	return err
}

func runStatus(ctx context.Context, fv *statusFlags, rio runnerIO) error {
	cfg, err := resolvedConfig(ctx, fv.Root)
	if err != nil {
		return err
	}
	return gographer.Status(ctx, cfg, gographer.BuildOptions{
		Verbose: fv.Verbose,
		Stdout:  rio.stdout,
		Stderr:  rio.stderr,
	})
}

func runWatch(ctx context.Context, fv *watchFlags, args []string, rio runnerIO) error {
	cfg, err := resolvedConfig(ctx, fv.Root)
	if err != nil {
		return err
	}
	opts := gographer.BuildOptions{
		Patterns:    args,
		Concurrency: fv.Concurrency,
		NoOverlay:   fv.NoOverlay,
		DryRun:      fv.DryRun,
		Verbose:     fv.Verbose,
		Timing:      fv.Timing,
		Timeout:     fv.Timeout,
		Stdout:      rio.stdout,
		Stderr:      rio.stderr,
	}
	return gographer.Watch(ctx, cfg, fv.Interval, fv.RefreshManifest, opts)
}

func runMCP(ctx context.Context, fv *mcpFlags, rio runnerIO) error {
	cfg, _ := cmdutil.ContextValue[gographer.Config](ctx)
	return gographer.RunMCP(ctx, gographer.MCPOptions{
		GographBin:   cfg.GographBin,
		ManifestName: cfg.ManifestName,
		Workspace:    fv.Workspace,
		DryRun:       fv.DryRun,
		Stdout:       rio.stdout,
	})
}

func main() {
	rio := defaultRunnerIO()
	ctx, cancel := context.WithCancelCause(context.Background())
	ctx = ctxlog.WithLogger(ctx, slog.New(slog.NewTextHandler(rio.stderr, nil)))
	cmdutil.HandleSignals(func() { cancel(cmdutil.ErrInterrupt) }, os.Interrupt)
	err := buildCLI(rio).Dispatch(ctx)
	if errors.Is(context.Cause(ctx), cmdutil.ErrInterrupt) {
		cmdutil.Exitf("%v", cmdutil.ErrInterrupt)
		return
	}
	if err != nil {
		cmdutil.Exitf("%v", err)
	}
}
