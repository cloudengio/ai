// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

//go:build darwin

package dashboard

import (
	"context"
	"fmt"

	macoscmdutil "cloudeng.io/macos/cmdutil"
	macoskeychain "cloudeng.io/macos/keychain/plugin"
)

// ICloudKeychainConfig configures macOS iCloud keychain access for keys and TLS certs.
type ICloudKeychainConfig struct {
	macoskeychain.Config `yaml:",inline"`
	Items                []string `yaml:"items,omitempty"`
}

// WithKeychainFS attaches the read-only and read-write macOS keychain
// filesystems to ctx.
func WithKeychainFS(ctx context.Context, kc ICloudKeychainConfig) (context.Context, error) {
	kcCfg := kc.Config
	kcCfg.UpdateInPlace = true
	ctx, err := macoscmdutil.WithKeychainFS(ctx, kcCfg)
	if err != nil {
		return ctx, fmt.Errorf("create keychain filesystem: %w", err)
	}
	return ctx, nil
}
