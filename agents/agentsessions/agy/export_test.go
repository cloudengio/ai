// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package agy

import "cloudeng.io/ai/agents/agentsessions"

var ParseHubArgs = parseHubArgs

// SetHubInfoFn replaces the function used to inspect a hub's process.
func SetHubInfoFn(c *Collector, fn func(pid int, defaultSurface agentsessions.Surface) (agentsessions.Surface, string)) {
	c.hubInfoFn = fn
}
