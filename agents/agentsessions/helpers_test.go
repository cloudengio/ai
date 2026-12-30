// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package agentsessions_test

import (
	"testing"

	"cloudeng.io/ai/agents/agentsessions"
)

func TestSupportsAny(t *testing.T) {
	c := newFake("mock") // supports "cli"
	for _, tc := range []struct {
		wanted []agentsessions.Surface
		want   bool
	}{
		{nil, true},
		{[]agentsessions.Surface{"cli"}, true},
		{[]agentsessions.Surface{"vscode", "cli"}, true},
		{[]agentsessions.Surface{"vscode"}, false},
	} {
		if got := agentsessions.SupportsAny(c, tc.wanted); got != tc.want {
			t.Errorf("SupportsAny(%v) = %v, want %v", tc.wanted, got, tc.want)
		}
	}
}

func TestTimeAndStringHelpers(t *testing.T) {
	if got := agentsessions.TruncateRunes("héllo", 3); got != "hé…" {
		t.Errorf("TruncateRunes: %q", got)
	}
	if got := agentsessions.TruncateRunes("abc", 5); got != "abc" {
		t.Errorf("TruncateRunes no-op: %q", got)
	}
	if got := agentsessions.NormalizeSpaces("  a \t b\n c "); got != "a b c" {
		t.Errorf("NormalizeSpaces: %q", got)
	}
}
