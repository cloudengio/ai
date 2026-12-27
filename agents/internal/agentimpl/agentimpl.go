// Copyright 2026 cloudeng llc. All rights reserved.
// Use of this source code is governed by the Apache-2.0
// license that can be found in the LICENSE file.

// Package agentimpl implements the parts of agentperms.Agent that are common
// to all agents. An agent supplies a Hooks value describing what is specific
// to it and implements its Merge, Replace, LoadScope and FormatGeneratedJSON
// methods by calling the corresponding functions in this package.
//
// The package is internal so that Hooks can grow as new agents need further
// customization without affecting users of the agents module.
package agentimpl

import (
	"io"

	"cloudeng.io/ai/agents/agentperms"
)

// Hooks describes the agent-specific parts of an agentperms.Agent. Only
// Sandbox is required: a nil function means the agent has nothing to do at
// that point.
type Hooks struct {
	// Sandbox lists the sandbox settings managed for the agent.
	Sandbox agentperms.SandboxSpec

	// ApplyTrusted applies the generated trusted workspaces once the
	// permissions and sandbox settings have been applied to req.TargetDoc.
	// It may modify req.TargetDoc and may return further documents to be
	// written, eg. a separate state file. No file is written until it returns.
	ApplyTrusted func(req TrustRequest) ([]Doc, error)

	// LoadTrusted returns the trusted workspaces recorded in statePath, if
	// the agent keeps them outside of its settings files.
	LoadTrusted func(statePath string) ([]string, error)

	// FormatTrusted adds the generated trusted workspaces to the documents
	// displayed by FormatGeneratedJSON. It may modify doc, which holds the
	// generated settings, and may return further documents to display. It is
	// only called if there are trusted workspaces.
	FormatTrusted func(doc *agentperms.SettingsDoc, trusted []string) ([]*agentperms.SettingsDoc, error)
}

// TrustRequest is passed to Hooks.ApplyTrusted.
type TrustRequest struct {
	Targets   agentperms.ScopeTargets
	TargetDoc *agentperms.SettingsDoc
	// GlobalDoc is the global settings document when writing to the local
	// scope, and nil otherwise.
	GlobalDoc *agentperms.SettingsDoc
	Generated *agentperms.AgentPermissions
	Replace   bool
	Policy    agentperms.ConflictPolicy
	WarnOut   io.Writer
}

// Doc is a settings document and the path it is to be written to.
type Doc struct {
	Path string
	Doc  *agentperms.SettingsDoc
}

// Merge implements agentperms.Agent.Merge.
func Merge(h Hooks, targets agentperms.ScopeTargets, generated *agentperms.AgentPermissions, opts agentperms.ApplyOptions) error {
	policy, err := opts.ConflictPolicy.Normalize()
	if err != nil {
		return err
	}
	return apply(h, targets, generated, opts, false, policy)
}

// Replace implements agentperms.Agent.Replace. Conflicts are always resolved
// using agentperms.ConflictDenyWins.
func Replace(h Hooks, targets agentperms.ScopeTargets, generated *agentperms.AgentPermissions, opts agentperms.ApplyOptions) error {
	return apply(h, targets, generated, opts, true, agentperms.ConflictDenyWins)
}

func apply(h Hooks, targets agentperms.ScopeTargets, generated *agentperms.AgentPermissions, opts agentperms.ApplyOptions, replace bool, policy agentperms.ConflictPolicy) error {
	target, targetDoc, globalDoc, err := agentperms.ResolveWriteDocs(opts.GlobalOnly, opts.LocalOnly, targets.GlobalPath, targets.LocalPath)
	if err != nil {
		return err
	}
	if replace {
		err = agentperms.ReplaceWithGlobal(targetDoc, globalDoc, generated, opts.ClearAsk, opts.WarnOut)
	} else {
		err = agentperms.MergeWithGlobal(targetDoc, globalDoc, generated, policy, opts.WarnOut)
	}
	if err != nil {
		return err
	}
	if err := agentperms.ApplySandbox(targetDoc, globalDoc, h.Sandbox, generated, replace, policy, opts.WarnOut); err != nil {
		return err
	}
	docs := []Doc{{Path: target, Doc: targetDoc}}
	if h.ApplyTrusted != nil {
		extra, err := h.ApplyTrusted(TrustRequest{
			Targets:   targets,
			TargetDoc: targetDoc,
			GlobalDoc: globalDoc,
			Generated: generated,
			Replace:   replace,
			Policy:    policy,
			WarnOut:   opts.WarnOut,
		})
		if err != nil {
			return err
		}
		docs = append(docs, extra...)
	}
	for _, d := range docs {
		if err := agentperms.WriteOrPrint(d.Doc, d.Path, opts.DryRun, opts.Backup, opts.Stdout); err != nil {
			return err
		}
	}
	return nil
}

// LoadScope implements agentperms.Agent.LoadScope.
func LoadScope(h Hooks, path, statePath string) (*agentperms.ShowScopeEntry, error) {
	entry, err := agentperms.LoadShowScope(path, h.Sandbox)
	if err != nil {
		return nil, err
	}
	if statePath == "" || h.LoadTrusted == nil {
		return entry, nil
	}
	trusted, err := h.LoadTrusted(statePath)
	if err != nil {
		return nil, err
	}
	if len(trusted) > 0 {
		entry.TrustedWorkspaces = agentperms.DedupSorted(append(entry.TrustedWorkspaces, trusted...))
	}
	return entry, nil
}

// FormatGeneratedJSON implements agentperms.Agent.FormatGeneratedJSON.
func FormatGeneratedJSON(h Hooks, w io.Writer, generated *agentperms.AgentPermissions) error {
	doc, err := agentperms.BuildGeneratedDoc(h.Sandbox, generated)
	if err != nil {
		return err
	}
	docs := []*agentperms.SettingsDoc{doc}
	if h.FormatTrusted != nil && len(generated.TrustedWorkspaces) > 0 {
		extra, err := h.FormatTrusted(doc, generated.TrustedWorkspaces)
		if err != nil {
			return err
		}
		docs = append(docs, extra...)
	}
	return agentperms.FormatGeneratedJSONDocs(w, docs...)
}
