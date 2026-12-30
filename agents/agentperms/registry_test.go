// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package agentperms_test

import (
	"errors"
	"slices"
	"testing"

	"cloudeng.io/ai/agents/agentperms"
	"cloudeng.io/ai/agents/agentperms/agy"
	"cloudeng.io/ai/agents/agentperms/claude"
	"cloudeng.io/cmdutil/registry"
)

func TestRegistry(t *testing.T) {
	// Registrations persist across runs with -count > 1.
	if len(agentperms.Names()) == 0 {
		agentperms.Register(claude.AgentName, claude.NewAgent)
		agentperms.Register(agy.AgentName, agy.NewAgent)
	}
	if got, want := agentperms.Names(), []string{"agy", "claude"}; !slices.Equal(got, want) {
		t.Errorf("Names: got %v, want %v", got, want)
	}
	for _, name := range agentperms.Names() {
		a, err := agentperms.New(t.Context(), name)
		if err != nil {
			t.Fatal(err)
		}
		if a.Name() != name {
			t.Errorf("New(%q) returned agent %q", name, a.Name())
		}
	}
	if _, err := agentperms.New(t.Context(), "unknown"); !errors.Is(err, registry.ErrUnknownKey) {
		t.Errorf("New(unknown): %v", err)
	}
}
