// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package agentsessions_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"cloudeng.io/ai/agents/agentsessions"
	"cloudeng.io/ai/agents/agentsessions/agy"
	"cloudeng.io/ai/agents/agentsessions/claude"
	"cloudeng.io/cmdutil/registry"
)

func TestRegistry(t *testing.T) {
	if len(agentsessions.Names()) == 0 { // registration persists across -count runs.
		agentsessions.Register(claude.AgentName, claude.NewCollector)
		agentsessions.Register(agy.AgentName, agy.NewCollector)
	}
	if got, want := agentsessions.Names(), []string{"agy", "claude"}; !slices.Equal(got, want) {
		t.Errorf("Names: got %v, want %v", got, want)
	}
	dir := t.TempDir()
	appDir := filepath.Join(dir, "antigravity")
	if err := os.MkdirAll(appDir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range agentsessions.Names() {
		// Non-string arguments are ignored.
		c, err := agentsessions.New(t.Context(), name, 42, appDir)
		if err != nil {
			t.Fatal(err)
		}
		if c.Name() != name {
			t.Errorf("New(%q) returned collector %q", name, c.Name())
		}
		// The directory argument is passed through to the collector.
		snap, err := agentsessions.Collect(t.Context(), agentsessions.Filter{IncludeEnded: true}, c)
		if err != nil || len(snap.Sessions) != 0 || len(snap.Errors) != 0 {
			t.Errorf("%v: Collect of an empty directory: %v, %v", name, snap, err)
		}
		if err := c.Close(); err != nil {
			t.Error(err)
		}
	}
	if _, err := agentsessions.New(t.Context(), "unknown"); !errors.Is(err, registry.ErrUnknownKey) {
		t.Errorf("New(unknown): %v", err)
	}
}
