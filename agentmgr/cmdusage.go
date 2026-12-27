// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

// Usage of agentmgr
//
//	Manage AI coding agent configurations
//
//	  claude - Manage Claude Code configurations
//	     agy - Manage Antigravity CLI (agy) configurations
//	sessions - List active and recent Claude Code and Antigravity sessions
//	   webui - Serve the authenticated local web dashboard
//	     jwt - JSON Web Token (JWT) key and authentication commands
//	  config - show the configuration, and its documentation.
//
// global flags: [--config=config.yaml]
//
//	-config value
//	  YAML configuration file, searched in current directory, ~/Library/Application
//	  Support/agentmgr on macOS and ~/.config/agentmgr (default config.yaml)
package main
