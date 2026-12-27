# Package [cloudeng.io/ai/agents/internal/agentimpl](https://pkg.go.dev/cloudeng.io/ai/agents/internal/agentimpl?tab=doc)

```go
import cloudeng.io/ai/agents/internal/agentimpl
```

Package agentimpl implements the parts of agentperms.Agent that are common
to all agents. An agent supplies a Hooks value describing what is specific
to it and implements its Merge, Replace, LoadScope and FormatGeneratedJSON
methods by calling the corresponding functions in this package.

The package is internal so that Hooks can grow as new agents need further
customization without affecting users of the agents module.

## Functions
### Func FormatGeneratedJSON
```go
func FormatGeneratedJSON(h Hooks, w io.Writer, generated *agentperms.AgentPermissions) error
```
FormatGeneratedJSON implements agentperms.Agent.FormatGeneratedJSON.

### Func LoadScope
```go
func LoadScope(h Hooks, path, statePath string) (*agentperms.ShowScopeEntry, error)
```
LoadScope implements agentperms.Agent.LoadScope.

### Func Merge
```go
func Merge(h Hooks, targets agentperms.ScopeTargets, generated *agentperms.AgentPermissions, opts agentperms.ApplyOptions) error
```
Merge implements agentperms.Agent.Merge.

### Func Replace
```go
func Replace(h Hooks, targets agentperms.ScopeTargets, generated *agentperms.AgentPermissions, opts agentperms.ApplyOptions) error
```
Replace implements agentperms.Agent.Replace. Conflicts are always resolved
using agentperms.ConflictDenyWins.



## Types
### Type Doc
```go
type Doc struct {
	Path string
	Doc  *agentperms.SettingsDoc
}
```
Doc is a settings document and the path it is to be written to.


### Type Hooks
```go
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
```
Hooks describes the agent-specific parts of an agentperms.Agent. Only
Sandbox is required: a nil function means the agent has nothing to do at
that point.


### Type TrustRequest
```go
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
```
TrustRequest is passed to Hooks.ApplyTrusted.





