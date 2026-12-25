// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

//go:build !darwin

package dashboard

import (
	"context"
)

// ICloudKeychainConfig is a no-op stub on non-macOS platforms.
type ICloudKeychainConfig struct {
	Items []string `yaml:"items,omitempty"`
}

// WithKeychainFS is a no-op on non-macOS platforms.
func WithKeychainFS(ctx context.Context, _ ICloudKeychainConfig) (context.Context, error) {
	return ctx, nil
}
