// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package dashboard

import (
	"cloudeng.io/ai/agents/agentsessions"
	"cloudeng.io/ai/agents/agentsessions/agy"
	"cloudeng.io/ai/agents/agentsessions/claude"
)

// NewScanner creates a Scanner for the specified directories (defaulting to
// ~/.claude and ~/.gemini/antigravity-cli when empty).
func NewScanner(claudeDir string, agyDirs []string, filter Filter) (*Scanner, error) {
	c, err := claude.New(claudeDir)
	if err != nil {
		return nil, err
	}
	a, err := agy.New(agyDirs...)
	if err != nil {
		return nil, err
	}
	return agentsessions.NewScanner(filter, c, a), nil
}
