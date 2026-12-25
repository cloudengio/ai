// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"cloudeng.io/ai/agentmgr/internal/dashboard"
	"cloudeng.io/cmdutil"
	"cloudeng.io/cmdutil/flags"
	"cloudeng.io/cmdutil/keys/keyscmd"
	"cloudeng.io/webapp/webauth/jwtutil/jwtcmd"
)

type sessionsFlags struct {
	Watch     bool               `subcmd:"watch,false,continuously refresh terminal output on changes"`
	Agents    flags.Commas       `subcmd:"agents,,'comma-separated list of agents: claude,agy (default: claude,agy)'"`
	Surface   string             `subcmd:"surface,,'filter by surface: cli, vscode, or app'"`
	ShowEnded bool               `subcmd:"show-ended,false,include ended sessions"`
	Since     time.Duration      `subcmd:"since,0s,only include ended sessions with activity within this duration"`
	Started   flags.TimeInterval `subcmd:"started,,'show sessions started within this date/time interval (e.g. 2026-12-01..2026-12-22)'"`
	Ended     flags.TimeInterval `subcmd:"ended,,'show sessions ended within this date/time interval (implies --show-ended)'"`
	Format    string             `subcmd:"format,text,output format: text or json"`
	Width     int                `subcmd:"width,0,override terminal width for text output"`
}

type webuiFlags struct {
	Listen      string       `subcmd:"listen,,loopback listen address for webui (overrides web_ui.listen_address; default 127.0.0.1:8088)"`
	OpenBrowser bool         `subcmd:"open-browser,false,open the web dashboard URL in the default browser"`
	Agents      flags.Commas `subcmd:"agents,,'comma-separated list of agents: claude,agy (default: claude,agy)'"`
	Surface     string       `subcmd:"surface,,'filter by surface: cli, vscode, or app'"`
}

type dashboardJWTCreateFlags struct {
	jwtcmd.CreateFlags
}

type dashboardJWTIssuerFlags struct {
	jwtcmd.IssuerFlags
}

func runSessions(ctx context.Context, fv *sessionsFlags, _ []string, rio runnerIO) error {
	if fv.Format != "text" && fv.Format != "json" {
		return fmt.Errorf("unsupported --format %q: must be text or json", fv.Format)
	}
	agents, err := validateDashboardFilter(fv.Agents.Values, fv.Surface)
	if err != nil {
		return err
	}
	home, scanner, err := newDashboardScanner(dashboard.Filter{
		Agents:       agents,
		Surface:      fv.Surface,
		IncludeEnded: fv.ShowEnded,
		Since:        fv.Since,
		Started:      fv.Started,
		Ended:        fv.Ended,
	})
	if err != nil {
		return err
	}

	render := func(snap dashboard.Snapshot) error {
		if fv.Format == "json" {
			return dashboard.RenderJSON(rio.stdout, snap)
		}
		return dashboard.RenderText(rio.stdout, snap, home, fv.Width)
	}

	if !fv.Watch {
		return render(scanner.Scan())
	}

	watchCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	var renderErr error
	err = scanner.Watch(watchCtx, func(snap dashboard.Snapshot) {
		if fv.Format == "text" {
			if _, werr := fmt.Fprint(rio.stdout, "\033[H\033[2J"); werr != nil {
				renderErr = werr
				cancel()
				return
			}
		}
		if rerr := render(snap); rerr != nil {
			renderErr = rerr
			cancel()
		}
	})
	if renderErr != nil {
		return renderErr
	}
	if errors.Is(err, context.Canceled) {
		return nil
	}
	return err
}

func runWebUI(ctx context.Context, fv *webuiFlags, _ []string, _ runnerIO) error {
	agents, err := validateDashboardFilter(fv.Agents.Values, fv.Surface)
	if err != nil {
		return err
	}
	_, scanner, err := newDashboardScanner(dashboard.Filter{
		Agents:       agents,
		Surface:      fv.Surface,
		IncludeEnded: true,
	})
	if err != nil {
		return err
	}
	cfg, _ := cmdutil.ContextValue[dashboard.Config](ctx)
	return dashboard.ServeWeb(ctx, scanner, cfg, fv.Listen, fv.OpenBrowser)
}

func newDashboardScanner(filter dashboard.Filter) (string, *dashboard.Scanner, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", nil, err
	}
	claudeDir := filepath.Join(home, ".claude")
	agyDirs := []string{
		filepath.Join(home, ".gemini", "antigravity-cli"),
		filepath.Join(home, ".gemini", "antigravity"),
	}
	scanner, err := dashboard.NewScanner(claudeDir, agyDirs, filter)
	if err != nil {
		return "", nil, err
	}
	return home, scanner, nil
}

func validateDashboardFilter(rawAgents []string, surface string) ([]string, error) {
	var agents []string
	for _, a := range rawAgents {
		name := strings.ToLower(strings.TrimSpace(a))
		switch name {
		case dashboard.AgentClaude, dashboard.AgentAgy:
			agents = append(agents, name)
		default:
			return nil, fmt.Errorf("unsupported --agents %q: must be claude or agy", a)
		}
	}
	if len(agents) == 0 {
		agents = []string{dashboard.AgentClaude, dashboard.AgentAgy}
	}
	switch strings.ToLower(surface) {
	case "", dashboard.SurfaceCLI, dashboard.SurfaceVSCode, dashboard.SurfaceApp:
	default:
		return nil, fmt.Errorf("unsupported --surface %q: must be cli, vscode, or app", surface)
	}
	return agents, nil
}

func runDashboardJWTCreate(ctx context.Context, fv *dashboardJWTCreateFlags, args []string) error {
	var keyFile string
	switch len(args) {
	case 0:
		if fv.KeychainItem == "" {
			return fmt.Errorf("expected <key-file.json> argument or --keychain-item")
		}
	case 1:
		keyFile = args[0]
	default:
		return fmt.Errorf("expected at most one <key-file.json> argument, got %d", len(args))
	}
	cfg, _ := cmdutil.ContextValue[dashboard.Config](ctx)
	if fv.KeychainItem != "" {
		if _, ok := keyscmd.ReadWriteKeychainFSFromContext(ctx); !ok {
			var err error
			ctx, err = dashboard.WithKeychainFS(ctx, cfg.ICloudKeychain)
			if err != nil {
				return err
			}
		}
	}
	return jwtcmd.Create(ctx, fv.CreateFlags, keyFile)
}

func runDashboardJWTIssuer(ctx context.Context, fv *dashboardJWTIssuerFlags, _ []string) error {
	cfg, _ := cmdutil.ContextValue[dashboard.Config](ctx)
	if cfg.JWTIssuer == nil {
		return fmt.Errorf("jwt_issuer is not configured")
	}
	var opts []jwtcmd.IssuerOption
	opts = append(opts,
		jwtcmd.WithDefaultSubject("agentmgr-admin"),
		jwtcmd.WithTLSOrganization("agentmgr-jwt-issuer"),
	)
	if cfg.WebUI.ListenAddress != "" {
		opts = append(opts, jwtcmd.WithDefaultRedirect(jwtcmd.ServerURL(cfg.WebUI.ListenAddress, cfg.WebUI.TLSCerts.Enabled())))
	}
	return jwtcmd.RunIssuer(ctx, *cfg.JWTIssuer, fv.IssuerFlags, opts...)
}
