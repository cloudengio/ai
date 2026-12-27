# Package [cloudeng.io/ai/agent/agentperms/agy](https://pkg.go.dev/cloudeng.io/ai/agent/agentperms/agy?tab=doc)

```go
import cloudeng.io/ai/agent/agentperms/agy
```

Package agy implements agentperms.Agent for Antigravity CLI (agy).

## Types
### Type Agent
```go
type Agent struct{}
```
Agent implements agentperms.Agent for Antigravity CLI (agy).

### Functions

```go
func New() Agent
```
New returns a new Antigravity CLI agentperms.Agent.



### Methods

```go
func (Agent) FormatGeneratedJSON(w io.Writer, generated *agentperms.AgentPermissions) error
```
FormatGeneratedJSON writes translated permissions in agy settings.json
format.


```go
func (Agent) LoadScope(path, _ string) (*agentperms.ShowScopeEntry, error)
```
LoadScope loads an agy settings file for display and drift analysis.


```go
func (Agent) Merge(targets agentperms.ScopeTargets, generated *agentperms.AgentPermissions, opts agentperms.ApplyOptions) error
```
Merge merges generated permissions, trustedWorkspaces, and sandbox settings
into the target scope(s).


```go
func (Agent) Name() string
```
Name returns "agy".


```go
func (Agent) Replace(targets agentperms.ScopeTargets, generated *agentperms.AgentPermissions, opts agentperms.ApplyOptions) error
```
Replace replaces managed permissions, trustedWorkspaces, and sandbox
settings in the target scope(s).


```go
func (Agent) ResolvePaths() (agentperms.ScopeTargets, error)
```
ResolvePaths returns ~/.gemini/antigravity-cli/settings.json and
.gemini/settings.json.


```go
func (Agent) Translate(ir *agentperms.IR, policy agentperms.UnsupportedPolicy, warnOut io.Writer) (*agentperms.AgentPermissions, error)
```
Translate converts an IR into Antigravity CLI (agy) permissions rules.




### Type SandboxConfig
```go
type SandboxConfig struct {
	Enabled *bool `yaml:"enabled,omitempty" json:"enabled,omitempty"`
	// ToolPermission is one of strict, request-review, proceed-in-sandbox or
	// always-proceed.
	ToolPermission string `yaml:"tool_permission,omitempty" json:"toolPermission,omitempty"`
	// AgentMode is one of default, accept-edits, plan or auto.
	AgentMode               string `yaml:"agent_mode,omitempty" json:"agentMode,omitempty"`
	AllowNonWorkspaceAccess *bool  `yaml:"allow_non_workspace_access,omitempty" json:"allowNonWorkspaceAccess,omitempty"`
}
```
SandboxConfig defines agy's terminal sandbox and execution mode settings.





