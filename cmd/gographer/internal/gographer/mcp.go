// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package gographer

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"cloudeng.io/cmdutil/cmdrunner"
)

// MCPOptions configures MCP server resolution and execution.
type MCPOptions struct {
	GographBin   string
	ManifestName string
	Workspace    bool
	DryRun       bool
	WorkDir      string
	Stdout       io.Writer
	ExecFn       func(argv0 string, argv, envv []string) error
}

// RunMCP resolves either the nearest enclosing .gograph-workspace.yml (when
// Workspace is true) or the enclosing Go module root (with GOWORK=off), and
// replaces the current process with `gograph [workspace] mcp <root>` unless
// DryRun is set.
func RunMCP(ctx context.Context, opts MCPOptions) error {
	if opts.GographBin == "" {
		opts.GographBin = "gograph"
	} else {
		opts.GographBin = expandHome(opts.GographBin)
	}
	if opts.ManifestName == "" {
		opts.ManifestName = DefaultManifestName
	}
	wd := opts.WorkDir
	if wd == "" {
		var err error
		wd, err = os.Getwd()
		if err != nil {
			return err
		}
	}

	repo := gitTopLevel(ctx, wd)
	if opts.Workspace {
		root, err := FindWorkspaceRoot(repo, opts.ManifestName)
		if err != nil {
			return fmt.Errorf("gograph-mcp: %w", err)
		}
		if opts.DryRun {
			if opts.Stdout != nil {
				_, _ = fmt.Fprintf(opts.Stdout, "workspace root: %s\n", root)
			}
			return nil
		}
		return execGograph(opts, "workspace", "mcp", root)
	}

	root := moduleRoot(ctx, wd, repo)
	if opts.DryRun {
		if opts.Stdout != nil {
			_, _ = fmt.Fprintf(opts.Stdout, "repository: %s\nroot:       %s\nGOWORK:     off\n", repo, root)
		}
		return nil
	}
	return execGograph(opts, "mcp", root)
}

func execGograph(opts MCPOptions, args ...string) error {
	binPath, err := exec.LookPath(opts.GographBin)
	if err != nil {
		return err
	}
	execFn := opts.ExecFn
	if execFn == nil {
		execFn = syscall.Exec
	}
	argv := append([]string{opts.GographBin}, args...)
	env := cmdrunner.AppendToOSEnv("GOWORK=off")
	return execFn(binPath, argv, env) //#nosec G204,G702 -- invoking configured gograph binary
}

func gitTopLevel(ctx context.Context, wd string) string {
	c := cmdrunner.New(cmdrunner.WithDir(wd))
	c.Run(ctx, "git", "rev-parse", "--show-toplevel")
	if c.Err() != nil {
		return wd
	}
	out := strings.TrimSpace(c.Last().Output())
	if out == "" {
		return wd
	}
	return out
}

func moduleRoot(ctx context.Context, wd, fallback string) string {
	c := cmdrunner.New(cmdrunner.WithDir(wd), cmdrunner.WithEnv("GOWORK=off"))
	c.Run(ctx, "go", "env", "GOMOD")
	if c.Err() != nil {
		return fallback
	}
	gomod := strings.TrimSpace(c.Last().Output())
	if gomod == "" || gomod == os.DevNull {
		return fallback
	}
	return filepath.Dir(gomod)
}
