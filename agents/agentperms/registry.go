// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package agentperms

import (
	"context"
	"fmt"

	"cloudeng.io/cmdutil/registry"
)

var agents registry.T[Agent]

// Register registers a factory for the Agent with the given name. Agent
// packages do not register themselves: applications call Register, once per
// agent, for the agents they support so that they only link those agents'
// implementations.
func Register(name string, factory registry.New[Agent]) {
	agents.Register(name, factory)
}

// New creates the Agent registered under name, passing args to its factory.
// The error wraps registry.ErrUnknownKey if no agent is registered under name.
func New(ctx context.Context, name string, args ...any) (Agent, error) {
	factory := agents.Get(name)
	if factory == nil {
		return nil, fmt.Errorf("agent %q: %w", name, registry.ErrUnknownKey)
	}
	return factory(ctx, args...)
}

// Names returns the sorted names of all registered Agents.
func Names() []string { return agents.Keys() }
