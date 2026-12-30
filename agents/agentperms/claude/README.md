# Package [cloudeng.io/ai/agents/agentperms/claude](https://pkg.go.dev/cloudeng.io/ai/agents/agentperms/claude?tab=doc)

```go
import cloudeng.io/ai/agents/agentperms/claude
```

Package claude implements agentperms.Agent for Claude Code.

## Constants
### AgentName
```go
const AgentName = "claude"
```
AgentName is the identifier returned by Agent.Name.



## Functions
### Func NewAgent
```go
func NewAgent(context.Context, ...any) (agentperms.Agent, error)
```
NewAgent is a cmdutil/registry factory for agentperms.Register; it ignores
its arguments.



## Types
### Type Agent
```go
type Agent struct{}
```
Agent implements agentperms.Agent for Claude Code.

### Functions

```go
func New() Agent
```
New returns a new Claude Code agentperms.Agent.



### Methods

```go
func (Agent) FormatGeneratedJSON(w io.Writer, generated *agentperms.AgentPermissions) error
```
FormatGeneratedJSON writes translated permissions in Claude settings.json
format, followed by the ~/.claude.json projects entries for any trusted
workspaces.


```go
func (Agent) LoadScope(path, statePath string) (*agentperms.ShowScopeEntry, error)
```
LoadScope loads a Claude settings file and, when statePath is
non-empty, adds the trusted projects from ~/.claude.json (those with
hasTrustDialogAccepted set) to the entry's TrustedWorkspaces, which are
otherwise taken from the settings file's own trustedWorkspaces key.


```go
func (Agent) Merge(targets agentperms.ScopeTargets, generated *agentperms.AgentPermissions, opts agentperms.ApplyOptions) error
```
Merge merges generated permissions into the target scope(s) and applies
trusted workspaces to ~/.claude.json.


```go
func (Agent) Name() string
```
Name returns AgentName ("claude").


```go
func (Agent) Replace(targets agentperms.ScopeTargets, generated *agentperms.AgentPermissions, opts agentperms.ApplyOptions) error
```
Replace replaces managed permissions in the target scope(s) and updates
trusted workspaces in ~/.claude.json.


```go
func (Agent) ResolvePaths() (agentperms.ScopeTargets, error)
```
ResolvePaths returns ~/.claude/settings.json, .claude/settings.local.json,
and ~/.claude.json.


```go
func (Agent) Translate(ir *agentperms.IR, policy agentperms.UnsupportedPolicy, warnOut io.Writer) (*agentperms.AgentPermissions, error)
```
Translate converts an IR into Claude Code permissions rules.




### Type SandboxConfig
```go
type SandboxConfig struct {
	Enabled           *bool                   `yaml:"enabled,omitempty" json:"enabled,omitempty"`
	FailIfUnavailable *bool                   `yaml:"fail_if_unavailable,omitempty" json:"failIfUnavailable,omitempty"`
	Filesystem        SandboxFilesystemConfig `yaml:"filesystem,omitempty" json:"filesystem,omitempty"`
	Network           SandboxNetworkConfig    `yaml:"network,omitempty" json:"network,omitempty"`
}
```
SandboxConfig defines Claude Code's Bash sandbox settings.


### Type SandboxFilesystemConfig
```go
type SandboxFilesystemConfig struct {
	AllowRead  []string `yaml:"allow_read,omitempty" json:"allowRead,omitempty"`
	DenyRead   []string `yaml:"deny_read,omitempty" json:"denyRead,omitempty"`
	AllowWrite []string `yaml:"allow_write,omitempty" json:"allowWrite,omitempty"`
	DenyWrite  []string `yaml:"deny_write,omitempty" json:"denyWrite,omitempty"`
}
```
SandboxFilesystemConfig defines OS-level filesystem rules for Claude's Bash
sandbox.


### Type SandboxNetworkConfig
```go
type SandboxNetworkConfig struct {
	AllowedDomains []string `yaml:"allowed_domains,omitempty" json:"allowedDomains,omitempty"`
}
```
SandboxNetworkConfig defines outbound domain rules for Claude's Bash
sandbox.





