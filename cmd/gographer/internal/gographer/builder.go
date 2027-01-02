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
func CleanStaleGoWork(root string, stdout io.Writer) (retErr error) {
	r, err := os.OpenRoot(root)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := r.Close(); cerr != nil && retErr == nil {
			retErr = cerr
		}
	}()
	return fs.WalkDir(r.FS(), ".", func(rel string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		depth := 0
		if rel != "." {
			depth = strings.Count(rel, "/") + 1
		}
		if d.IsDir() {
			if depth > 3 || (d.Name() != "." && strings.HasPrefix(d.Name(), ".")) {
				return fs.SkipDir
			}
			return nil
		}
		if d.Name() == "go.work.gograph" {
			if stdout != nil {
				_, _ = fmt.Fprintf(stdout, "removing stale %s\n", filepath.Join(root, filepath.FromSlash(rel)))
			}
			return r.Remove(filepath.FromSlash(rel))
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
	dirs, byDir, skipped := selectBuildDirs(cfg.WorkspaceRoot, selected, opts.Stdout)
	summary := BuildSummary{Skipped: skipped}

	results := runMemberBuilds(ctx, cfg, dirs, byDir, opts)
	recordBuildResults(results, byDir, opts, &summary)
	printBuildSummary(opts.Stdout, summary)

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

func selectBuildDirs(root string, repos []ManifestRepo, stdout io.Writer) ([]string, map[string]ManifestRepo, int) {
	dirs := make([]string, 0, len(repos))
	byDir := make(map[string]ManifestRepo, len(repos))
	skipped := 0
	for _, r := range repos {
		dir := filepath.Join(root, filepath.FromSlash(r.Path))
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			if stdout != nil {
				_, _ = fmt.Fprintf(stdout, "== %s: not present, skipped\n", r.Path)
			}
			skipped++
			continue
		}
		dirs = append(dirs, dir)
		byDir[dir] = r
	}
	return dirs, byDir, skipped
}

func runMemberBuilds(ctx context.Context, cfg Config, dirs []string, byDir map[string]ManifestRepo, opts BuildOptions) cmdrunner.Results {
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
	return chain.Results()
}

func recordBuildResults(results cmdrunner.Results, byDir map[string]ManifestRepo, opts BuildOptions, summary *BuildSummary) {
	for _, res := range results {
		r := byDir[res.Spec.Dir]
		summary.Built++
		combined := string(res.Stdout) + string(res.Stderr)
		if opts.Stdout != nil && !opts.DryRun {
			label := r.Path
			if len(r.ExcludeDirs) > 0 {
				label += " (excluding " + strings.Join(r.ExcludeDirs, ",") + ")"
			}
			_, _ = fmt.Fprintf(opts.Stdout, "== %s\n", label)
			writeIndented(opts.Stdout, combined)
		}
		if res.Err != nil {
			summary.Failed = append(summary.Failed, r.Path)
			continue
		}
		if strings.Contains(combined, "precise enrichment failed") {
			summary.Fallbacks = append(summary.Fallbacks, r.Path)
		}
	}
}

func printBuildSummary(w io.Writer, summary BuildSummary) {
	if w == nil {
		return
	}
	_, _ = fmt.Fprintf(w, "\nbuilt %d member(s)\n", summary.Built)
	if len(summary.Fallbacks) > 0 {
		_, _ = fmt.Fprintf(w, "precise analysis unavailable (AST only): %s\n", strings.Join(summary.Fallbacks, " "))
	}
	if len(summary.Failed) > 0 {
		_, _ = fmt.Fprintf(w, "failed to build: %s\n", strings.Join(summary.Failed, " "))
	}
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
		runWatchIteration(ctx, cfg, run, interval, refreshManifest, opts)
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

func runWatchIteration(ctx context.Context, cfg Config, run int, interval time.Duration, refreshManifest bool, opts BuildOptions) {
	start := time.Now()
	ctxlog.Info(ctx, "watch run starting", "run", run)

	m, err := loadWatchManifest(ctx, cfg, run, refreshManifest, opts.DryRun)
	if err != nil {
		return
	}

	summary, err := Build(ctx, cfg, m, opts)
	if ctx.Err() != nil {
		return
	}
	elapsed := time.Since(start).Round(time.Millisecond)
	nextRun := time.Now().Add(interval).Format(time.TimeOnly)
	if err != nil {
		ctxlog.Error(ctx, "watch run failed",
			"run", run,
			"duration", elapsed,
			"error", err,
			"built", summary.Built,
			"skipped", summary.Skipped,
			"fallbacks", len(summary.Fallbacks),
			"failed", len(summary.Failed),
			"next_run", nextRun,
		)
		return
	}
	ctxlog.Info(ctx, "watch run finished",
		"run", run,
		"duration", elapsed,
		"built", summary.Built,
		"skipped", summary.Skipped,
		"fallbacks", len(summary.Fallbacks),
		"failed", len(summary.Failed),
		"next_run", nextRun,
	)
}

func loadWatchManifest(ctx context.Context, cfg Config, run int, refreshManifest, dryRun bool) (*Manifest, error) {
	if refreshManifest && len(cfg.Groups) > 0 {
		ctxlog.Info(ctx, "refreshing manifest", "run", run)
		m, _, err := GenerateAndWriteManifest(cfg, !dryRun)
		if err != nil {
			ctxlog.Error(ctx, "manifest refresh failed", "run", run, "error", err)
			return nil, err
		}
		ctxlog.Info(ctx, "manifest ready", "run", run, "members", len(m.Repositories))
		return m, nil
	}
	m, err := LoadManifest(cfg.ManifestPath())
	if err != nil {
		ctxlog.Error(ctx, "manifest load failed", "run", run, "error", err)
		return nil, err
	}
	ctxlog.Info(ctx, "manifest loaded", "run", run, "members", len(m.Repositories))
	return m, nil
}

func writeIndented(w io.Writer, s string) {
	for line := range strings.SplitSeq(strings.TrimRight(s, "\n"), "\n") {
		if line == "" {
			continue
		}
		_, _ = fmt.Fprintf(w, "   %s\n", line)
	}
}
