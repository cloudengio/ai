// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package main

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"cloudeng.io/ai/agents/agentsessions"
	"cloudeng.io/ai/cmd/agentmgr/internal/dashboard"
	"cloudeng.io/cmdutil"
	"cloudeng.io/cmdutil/flags"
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
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	sessions, err := newDashboardSessions(ctx, fv.Agents.Values, fv.Surface, dashboard.Filter{
		IncludeEnded: fv.ShowEnded,
		Since:        fv.Since,
		Started:      fv.Started,
		Ended:        fv.Ended,
	})
	if err != nil {
		return err
	}
	defer func() { _ = sessions.Close() }()

	render := func(snap dashboard.Snapshot) error {
		if fv.Format == "json" {
			return dashboard.RenderJSON(rio.stdout, snap)
		}
		return dashboard.RenderText(rio.stdout, snap, home, fv.Width)
	}

	if !fv.Watch {
		snap, err := sessions.Collect(ctx)
		if err != nil {
			return err
		}
		return render(snap)
	}

	return sessions.Watch(ctx, func(snap dashboard.Snapshot) error {
		if fv.Format == "text" {
			if _, err := fmt.Fprint(rio.stdout, "\033[H\033[2J"); err != nil {
				return err
			}
		}
		return render(snap)
	})
}

func runWebUI(ctx context.Context, fv *webuiFlags, _ []string, _ runnerIO) error {
	sessions, err := newDashboardSessions(ctx, fv.Agents.Values, fv.Surface, dashboard.Filter{
		IncludeEnded: true,
	})
	if err != nil {
		return err
	}
	defer func() { _ = sessions.Close() }()
	cfg, _ := cmdutil.ContextValue[dashboard.Config](ctx)
	return dashboard.ServeWeb(ctx, sessions, cfg, fv.Listen, fv.OpenBrowser)
}

// newDashboardSessions returns the Sessions for filter, extended with the
// agents named in rawAgents (all registered agents if none are named) and
// the surface, which must be one that those agents support.
func newDashboardSessions(ctx context.Context, rawAgents []string, surface string, filter dashboard.Filter) (dashboard.Sessions, error) {
	agents, err := validateAgents(rawAgents)
	if err != nil {
		return dashboard.Sessions{}, err
	}
	sessions := dashboard.Sessions{
		Collectors: make([]agentsessions.Collector, 0, len(agents)),
	}
	for _, name := range agents {
		c, err := agentsessions.New(ctx, name)
		if err != nil {
			_ = sessions.Close()
			return dashboard.Sessions{}, err
		}
		sessions.Collectors = append(sessions.Collectors, c)
	}
	surfaces, err := validateSurface(sessions.Collectors, surface)
	if err != nil {
		_ = sessions.Close()
		return dashboard.Sessions{}, err
	}
	filter.Agents, filter.Surfaces = agents, surfaces
	sessions.Filter = filter
	return sessions, nil
}

// validateAgents returns the normalized agent names in rawAgents, or all
// registered agents if there are none.
func validateAgents(rawAgents []string) ([]string, error) {
	registered := agentsessions.Names()
	if len(rawAgents) == 0 {
		return registered, nil
	}
	agents := make([]string, 0, len(rawAgents))
	for _, a := range rawAgents {
		name := strings.ToLower(strings.TrimSpace(a))
		if !slices.Contains(registered, name) {
			return nil, fmt.Errorf("unsupported --agents %q: must be one of %s", a, strings.Join(registered, ", "))
		}
		agents = append(agents, name)
	}
	return agents, nil
}

// validateSurface returns the surface to filter on, if any, which must be
// supported by at least one of collectors.
func validateSurface(collectors []agentsessions.Collector, surface string) ([]dashboard.Surface, error) {
	s := dashboard.Surface(strings.ToLower(strings.TrimSpace(surface)))
	if s == "" {
		return nil, nil
	}
	var supported []string
	for _, c := range collectors {
		for _, sf := range c.Surfaces() {
			if sf == s {
				return []dashboard.Surface{s}, nil
			}
			if !slices.Contains(supported, string(sf)) {
				supported = append(supported, string(sf))
			}
		}
	}
	return nil, fmt.Errorf("unsupported --surface %q: must be one of %s", surface, strings.Join(supported, ", "))
}

func runDashboardJWTCreate(ctx context.Context, fv *dashboardJWTCreateFlags, args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("expected exactly one <key-file.json> or - argument, got %d", len(args))
	}
	return jwtcmd.Create(ctx, fv.CreateFlags, args[0])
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
