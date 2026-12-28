// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

//go:build !darwin && !linux

package agentsessions

// IsProcessAlive reports false on unsupported platforms.
func IsProcessAlive(_ int, _ string) bool {
	return false
}

// IsLockHeld reports false on unsupported platforms.
func IsLockHeld(_ string) (bool, error) {
	return false, nil
}
