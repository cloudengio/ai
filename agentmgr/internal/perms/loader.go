// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

package perms

import (
	"context"
	"fmt"
	"os"
	"path"
	"regexp"
	"strings"

	"cloudeng.io/cmdutil/cmdyaml"
	"cloudeng.io/cmdutil/permissions"
	"cloudeng.io/file/localfs"
)

// LoadOptions configures YAML loading and variable expansion.
type LoadOptions struct {
	ExpandEnv   bool
	Vars        map[string]string
	ListVars    map[string][]string
	BuiltinYAML []byte
}

type builtinFS struct {
	*localfs.T
	name string
	data []byte
}

func (b *builtinFS) ReadFileCtx(ctx context.Context, name string) ([]byte, error) {
	if name == b.name {
		return b.data, nil
	}
	return b.T.ReadFileCtx(ctx, name)
}

// Load parses one or more cmdutil/permissions YAML files and validates the
// resulting Config via Config.Compile.
func Load(ctx context.Context, files []string, opts LoadOptions) (*permissions.Config, error) {
	yamlOpts := []cmdyaml.Option{
		cmdyaml.WithYAMLVariables("variables"),
		cmdyaml.WithAppendSequences(),
	}
	if len(opts.BuiltinYAML) > 0 {
		const builtinName = "builtin.yaml"
		yamlOpts = append(yamlOpts, cmdyaml.WithFS(&builtinFS{
			T:    localfs.New(),
			name: builtinName,
			data: opts.BuiltinYAML,
		}))
		files = append([]string{builtinName}, files...)
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("at least one YAML file is required")
	}
	if opts.ExpandEnv || len(opts.Vars) > 0 || len(opts.ListVars) > 0 {
		yamlOpts = append(yamlOpts, cmdyaml.WithExpandMapping(func(k string) string {
			if v, ok := opts.Vars[k]; ok {
				return v
			}
			if vals, ok := opts.ListVars[k]; ok {
				return formatListArgs(vals)
			}
			if opts.ExpandEnv {
				if v, ok := os.LookupEnv(k); ok {
					return v
				}
			}
			return ""
		}))
	}
	cfg, err := permissions.ParseYAMLFiles(ctx, files, yamlOpts...)
	if err != nil {
		return nil, err
	}
	if _, err := cfg.Compile(ctx, permissions.DefaultRegistry(), validationRegistry(), permissions.AccessFuncs()); err != nil {
		return nil, err
	}
	return cfg, nil
}

func formatListArgs(vals []string) string {
	quoted := make([]string, len(vals))
	for i, v := range vals {
		escaped := strings.ReplaceAll(v, `\`, `\\`)
		escaped = strings.ReplaceAll(escaped, `'`, `\'`)
		quoted[i] = "'" + escaped + "'"
	}
	return strings.Join(quoted, ", ")
}

type noopPerm struct {
	kind string
}

func (p *noopPerm) Kind() string           { return p.kind }
func (p *noopPerm) Args(_ ...string) error { return nil }

type actionValidatePerm struct{}

func (*actionValidatePerm) Kind() string { return permissions.KindAction }
func (*actionValidatePerm) Args(args ...string) error {
	if len(args) == 0 {
		return fmt.Errorf("action: requires at least one pattern")
	}
	for _, a := range args {
		if a == "" {
			return fmt.Errorf("action: empty pattern")
		}
		if _, err := regexp.Compile(a); err != nil {
			return fmt.Errorf("action: invalid regex %q: %w", a, err)
		}
	}
	return nil
}

func validationRegistry() *permissions.Registry {
	reg := &permissions.Registry{}
	permissions.Register(reg, permissions.FuncAction, func(context.Context, ...any) (*actionValidatePerm, error) {
		return &actionValidatePerm{}, nil
	})
	permissions.Register(reg, permissions.FuncSignal, func(context.Context, ...any) (*noopPerm, error) {
		return &noopPerm{kind: permissions.KindSignal}, nil
	})
	permissions.Register(reg, "trusted_workspace", func(context.Context, ...any) (*trustedWorkspacePerm, error) {
		return &trustedWorkspacePerm{}, nil
	})
	return reg
}

type trustedWorkspacePerm struct{}

func (*trustedWorkspacePerm) Kind() string { return "trusted-workspace" }
func (*trustedWorkspacePerm) Args(args ...string) error {
	if len(args) == 0 {
		return fmt.Errorf("trusted_workspace: requires at least one workspace path")
	}
	for _, a := range args {
		if _, err := normalizeTrustedWorkspacePath(a); err != nil {
			return err
		}
	}
	return nil
}

func normalizeTrustedWorkspacePath(raw string) (string, error) {
	if raw == "" {
		return "", fmt.Errorf("trusted_workspace: empty workspace path")
	}
	s := strings.TrimSuffix(raw, "/**")
	if s == "" {
		s = "/"
	}
	if !path.IsAbs(s) {
		return "", fmt.Errorf("trusted_workspace: workspace path %q must be absolute", raw)
	}
	if strings.ContainsAny(s, "*?[") {
		return "", fmt.Errorf("trusted_workspace: wildcards are not supported in workspace path %q", raw)
	}
	return path.Clean(s), nil
}
