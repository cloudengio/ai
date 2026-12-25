// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package dashboard

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"cloudeng.io/cmdutil/cmdconfig"
	"cloudeng.io/cmdutil/keys"
	"cloudeng.io/webapp/webappcmd"
	"cloudeng.io/webapp/webauth/jwtutil/jwtcmd"
)

// ConfigSpec returns the cmdconfig.Spec used to locate config.yaml in the
// current directory, ~/Library/Application Support/agentmgr on macOS, or
// ~/.config/agentmgr.
func ConfigSpec() cmdconfig.Spec {
	return cmdconfig.Spec{
		Path:      cmdconfig.SearchPathFor("agentmgr", "agentmgr"),
		FirstOnly: []cmdconfig.FileType{cmdconfig.FileTypeYAML},
	}
}

// WebUIConfig configures the web dashboard UI, JWT verification, and TLS.
type WebUIConfig struct {
	ListenAddress   string                    `yaml:"listen_address,omitempty" doc:"address for the web UI/API HTTP server, e.g. 127.0.0.1:8088"`
	JWTVerification *jwtcmd.VerifierConfig    `yaml:"jwt_verifier,omitempty" doc:"configuration for JWT verification"`
	TLSCerts        webappcmd.ServerTLSConfig `yaml:"tls_certs,omitempty" doc:"TLS certificate and policy configuration for serving HTTPS"`
}

// Config configures the agent-dashboard web UI, JWT auth, and TLS.
type Config struct {
	Keys           []string             `yaml:"keys,omitempty" doc:"list of key files (keys.Info JSON or YAML) to load"`
	ICloudKeychain ICloudKeychainConfig `yaml:"icloud_keychain,omitempty" doc:"macOS iCloud keychain configuration for loading keys"`
	WebUI          WebUIConfig          `yaml:"web_ui,omitempty" doc:"configuration for the web dashboard UI and API"`
	JWTIssuer      *jwtcmd.IssuerConfig `yaml:"jwt_issuer,omitempty" doc:"configuration for the one-shot JWT cookie issuer"`
}

func (c Config) usesKeychain() bool {
	if len(c.ICloudKeychain.Items) > 0 || c.WebUI.TLSCerts.SelfSignedKeychainItem != "" {
		return true
	}
	return c.JWTIssuer != nil && c.JWTIssuer.TLSCerts.SelfSignedKeychainItem != ""
}

// WithKeysContext attaches an InMemoryKeyStore to ctx and loads any keys
// configured in cfg (local files and, on darwin, iCloud keychain items).
func WithKeysContext(ctx context.Context, cfg Config) (context.Context, error) {
	ks := keys.NewInMemoryKeyStore()
	ctx = keys.ContextWithKeyStore(ctx, ks)
	if cfg.usesKeychain() {
		var err error
		ctx, err = WithKeychainFS(ctx, cfg.ICloudKeychain)
		if err != nil {
			return ctx, err
		}
	}
	expanded := make([]string, len(cfg.Keys))
	for i, k := range cfg.Keys {
		expanded[i] = expandHome(k)
	}
	if err := jwtcmd.LoadKeys(ctx, ks, expanded, cfg.ICloudKeychain.Items); err != nil {
		return ctx, err
	}
	return ctx, nil
}

func ensureKeysContext(ctx context.Context, cfg Config) (context.Context, error) {
	if _, ok := keys.KeyStoreFromContext(ctx); ok {
		return ctx, nil
	}
	return WithKeysContext(ctx, cfg)
}

func expandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			if p == "~" {
				return home
			}
			return filepath.Join(home, p[2:])
		}
	}
	return p
}
