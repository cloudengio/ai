// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package gographer

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"cloudeng.io/cmdutil/cmdrunner"
	"cloudeng.io/logging/ctxlog"
)

// BuildOptions controls gograph workspace builds and status checks.
type BuildOptions struct {
	Patterns    []string
	Concurrency int
	NoOverlay   bool
	DryRun      bool
	Verbose     bool
	Timing      bool
	Timeout     time.Duration
	Stdout      io.Writer
	Stderr      io.Writer
	Executor    cmdrunner.Executor
}

// BuildSummary summarizes the outcome of a workspace build.
type BuildSummary struct {
	Built     int
	Skipped   int
	Fallbacks []string
	Failed    []string
}

// CleanStaleGoWork removes leftover go.work.gograph files up to maxDepth 3 under root.
func CleanStaleGoWork(root string, stdout io.Writer) error {
	return filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		depth := 0
		if rel != "." {
			depth = strings.Count(filepath.ToSlash(rel), "/") + 1
		}
		if d.IsDir() {
			if depth > 3 || (d.Name() != "." && strings.HasPrefix(d.Name(), ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Name() == "go.work.gograph" {
			if stdout != nil {
				_, _ = fmt.Fprintf(stdout, "removing stale %s\n", path)
			}
			return os.Remove(path)
		}
		return nil
	})
}

// FilterRepos returns the manifest repositories matching any substring in patterns
// (or all repositories if patterns is empty).
func FilterRepos(repos []ManifestRepo, patterns []string) []ManifestRepo {
	if len(patterns) == 0 {
		return slices.Clone(repos)
	}
	var out []ManifestRepo
	for _, r := range repos {
		for _, p := range patterns {
			if strings.Contains(r.Path, p) || strings.Contains(r.ID, p) {
				out = append(out, r)
				break
			}
		}
	}
	return out
}

func (o BuildOptions) executor(dryPrefix string) cmdrunner.Executor {
	if o.Executor != nil {
		return o.Executor
	}
	if o.DryRun {
		return cmdrunner.NewDryRunExecutor(func(spec cmdrunner.Spec) {
			if o.Stdout != nil {
				dir := spec.Dir
				if dir == "" {
					dir = "."
				}
				_, _ = fmt.Fprintf(o.Stdout, "[dry-run] (%s) %s%s\n",
					dir, dryPrefix, cmdrunner.FormatCommandLine(spec.Name, spec.Args...))
			}
		})
	}
	return nil
}

func (o BuildOptions) chainOptions(withStdio bool, concurrency int) []cmdrunner.Option {
	opts := []cmdrunner.Option{
		cmdrunner.WithEnv("GOWORK=off"),
		cmdrunner.WithVerbose(o.Verbose),
		cmdrunner.WithTiming(o.Timing),
	}
	if concurrency > 0 {
		opts = append(opts, cmdrunner.WithConcurrency(concurrency))
	}
	if withStdio && o.Stdout != nil {
		opts = append(opts, cmdrunner.WithStdout(o.Stdout))
	}
	if o.Stderr != nil {
		opts = append(opts, cmdrunner.WithOutput(o.Stderr))
		if withStdio {
			opts = append(opts, cmdrunner.WithStderr(o.Stderr))
		}
	}
	if exec := o.executor("GOWORK=off "); exec != nil {
		opts = append(opts, cmdrunner.WithExecutor(exec))
	}
	return opts
}

// Build builds each selected member of m with `gograph build --precise` (with
// GOWORK=off) and then builds and checks the workspace overlay unless NoOverlay
// is set.
func Build(ctx context.Context, cfg Config, m *Manifest, opts BuildOptions) (BuildSummary, error) {
	if cfg.Build.CleanStaleGoWork && !opts.DryRun {
		if err := CleanStaleGoWork(cfg.WorkspaceRoot, opts.Stdout); err != nil {
			return BuildSummary{}, fmt.Errorf("cleaning stale go.work.gograph: %w", err)
		}
	}

	selected := FilterRepos(m.Repositories, opts.Patterns)
	var (
		dirs    = make([]string, 0, len(selected))
		byDir   = make(map[string]ManifestRepo, len(selected))
		summary BuildSummary
	)
	for _, r := range selected {
		dir := filepath.Join(cfg.WorkspaceRoot, filepath.FromSlash(r.Path))
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			if opts.Stdout != nil {
				_, _ = fmt.Fprintf(opts.Stdout, "== %s: not present, skipped\n", r.Path)
			}
			summary.Skipped++
			continue
		}
		dirs = append(dirs, dir)
		byDir[dir] = r
	}

	concurrency := opts.Concurrency
	if concurrency <= 0 {
		concurrency = cfg.Build.Concurrency
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = cfg.Build.Timeout
	}

	chain := cmdrunner.New(opts.chainOptions(false, concurrency)...)
	chain.ForEachDir(dirs, true, func(c *cmdrunner.Chain, dir string) {
		r := byDir[dir]
		args := []string{"build", "--precise"}
		if len(r.ExcludeDirs) > 0 {
			args = append(args, "--exclude-dirs="+strings.Join(r.ExcludeDirs, ","))
		}
		args = append(args, ".")

		stepCtx := ctx
		if timeout > 0 {
			var cancel context.CancelFunc
			stepCtx, cancel = context.WithTimeout(ctx, timeout)
			defer cancel()
		}
		c.Run(stepCtx, cfg.GographBin, args...)
	})

	for _, res := range chain.Results() {
		r := byDir[res.Spec.Dir]
		summary.Built++
		if opts.Stdout != nil && !opts.DryRun {
			label := r.Path
			if len(r.ExcludeDirs) > 0 {
				label += " (excluding " + strings.Join(r.ExcludeDirs, ",") + ")"
			}
			_, _ = fmt.Fprintf(opts.Stdout, "== %s\n", label)
			writeIndented(opts.Stdout, string(res.Stdout)+string(res.Stderr))
		}
		if res.Err != nil {
			summary.Failed = append(summary.Failed, r.Path)
			continue
		}
		if strings.Contains(string(res.Stdout)+string(res.Stderr), "precise enrichment failed") {
			summary.Fallbacks = append(summary.Fallbacks, r.Path)
		}
	}

	if opts.Stdout != nil {
		_, _ = fmt.Fprintf(opts.Stdout, "\nbuilt %d member(s)\n", summary.Built)
		if len(summary.Fallbacks) > 0 {
			_, _ = fmt.Fprintf(opts.Stdout, "precise analysis unavailable (AST only): %s\n", strings.Join(summary.Fallbacks, " "))
		}
		if len(summary.Failed) > 0 {
			_, _ = fmt.Fprintf(opts.Stdout, "failed to build: %s\n", strings.Join(summary.Failed, " "))
		}
	}

	if !opts.NoOverlay {
		if err := runOverlay(ctx, cfg, opts); err != nil {
			return summary, err
		}
	}

	if len(summary.Failed) > 0 {
		return summary, fmt.Errorf("%d member(s) failed to build: %s", len(summary.Failed), strings.Join(summary.Failed, ", "))
	}
	return summary, nil
}

func runOverlay(ctx context.Context, cfg Config, opts BuildOptions) error {
	if opts.Stdout != nil {
		_, _ = fmt.Fprintln(opts.Stdout, "\n== workspace overlay")
	}
	c := cmdrunner.New(opts.chainOptions(true, 0)...)
	c.Run(ctx, cfg.GographBin, "workspace", "build", cfg.WorkspaceRoot)
	c.Run(ctx, cfg.GographBin, "workspace", "status", cfg.WorkspaceRoot)
	return c.Err()
}

// Status runs `gograph workspace status` for cfg.WorkspaceRoot.
func Status(ctx context.Context, cfg Config, opts BuildOptions) error {
	c := cmdrunner.New(opts.chainOptions(true, 0)...)
	c.Run(ctx, cfg.GographBin, "workspace", "status", cfg.WorkspaceRoot)
	return c.Err()
}

// Watch periodically refreshes the manifest (when refreshManifest is true) and
// runs Build immediately and on every interval tick until ctx is cancelled.
func Watch(ctx context.Context, cfg Config, interval time.Duration, refreshManifest bool, opts BuildOptions) error {
	if interval <= 0 {
		interval = cfg.Build.Interval
	}
	ctxlog.Info(ctx, "watch starting",
		"root", cfg.WorkspaceRoot,
		"interval", interval,
		"refresh_manifest", refreshManifest,
		"patterns", opts.Patterns,
	)

	run := 0
	runOnce := func() {
		run++
		start := time.Now()
		ctxlog.Info(ctx, "watch run starting", "run", run)

		var m *Manifest
		var err error
		if refreshManifest && len(cfg.Groups) > 0 {
			ctxlog.Info(ctx, "refreshing manifest", "run", run)
			m, _, err = GenerateAndWriteManifest(cfg, !opts.DryRun)
			if err != nil {
				ctxlog.Error(ctx, "manifest refresh failed", "run", run, "error", err)
				return
			}
			ctxlog.Info(ctx, "manifest ready", "run", run, "members", len(m.Repositories))
		} else {
			m, err = LoadManifest(cfg.ManifestPath())
			if err != nil {
				ctxlog.Error(ctx, "manifest load failed", "run", run, "error", err)
				return
			}
			ctxlog.Info(ctx, "manifest loaded", "run", run, "members", len(m.Repositories))
		}

		summary, err := Build(ctx, cfg, m, opts)
		elapsed := time.Since(start).Round(time.Millisecond)
		nextRun := time.Now().Add(interval)
		if err != nil && ctx.Err() == nil {
			ctxlog.Error(ctx, "watch run failed",
				"run", run,
				"duration", elapsed,
				"error", err,
				"built", summary.Built,
				"skipped", summary.Skipped,
				"fallbacks", len(summary.Fallbacks),
				"failed", len(summary.Failed),
				"next_run", nextRun.Format(time.TimeOnly),
			)
			return
		}
		if ctx.Err() != nil {
			return
		}
		ctxlog.Info(ctx, "watch run finished",
			"run", run,
			"duration", elapsed,
			"built", summary.Built,
			"skipped", summary.Skipped,
			"fallbacks", len(summary.Fallbacks),
			"failed", len(summary.Failed),
			"next_run", nextRun.Format(time.TimeOnly),
		)
	}

	runOnce()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			ctxlog.Info(ctx, "watch stopping")
			return nil
		case <-ticker.C:
			runOnce()
		}
	}
}

func writeIndented(w io.Writer, s string) {
	for line := range strings.SplitSeq(strings.TrimRight(s, "\n"), "\n") {
		if line == "" {
			continue
		}
		_, _ = fmt.Fprintf(w, "   %s\n", line)
	}
}
