# Package [cloudeng.io/ai/agentmgr/internal/perms](https://pkg.go.dev/cloudeng.io/ai/agentmgr/internal/perms?tab=doc)

```go
import cloudeng.io/ai/agentmgr/internal/perms
```


## Functions
### Func FormatUnified
```go
func FormatUnified(w io.Writer, doc *SettingsDoc, generated *AgentPermissions) error
```
FormatUnified writes a line-oriented unified diff of the existing vs
generated permissions JSON objects.

### Func Load
```go
func Load(ctx context.Context, files []string, opts LoadOptions) (*permissions.Config, error)
```
Load parses one or more cmdutil/permissions YAML files and validates the
resulting Config via Config.Compile.

### Func Merge
```go
func Merge(doc *SettingsDoc, generated *AgentPermissions, policy ConflictPolicy, warnOut io.Writer) error
```
Merge combines generated permissions into doc according to conflictPolicy.

### Func Replace
```go
func Replace(doc *SettingsDoc, generated *AgentPermissions, clearAsk bool) error
```
Replace overwrites doc's allow and deny lists with generated, preserving ask
unless clearAsk is true.

### Func ResolveGlobalAndLocalPaths
```go
func ResolveGlobalAndLocalPaths(agent string) (globalPath, localPath string, err error)
```
ResolveGlobalAndLocalPaths returns the default global and local settings
file paths for the given agent.

### Func ResolveTargetPath
```go
func ResolveTargetPath(agent, scope, explicitTarget string) (string, error)
```
ResolveTargetPath resolves the agent settings.json path from agent, scope,
and an optional explicit target override.



## Types
### Type AgentPermissions
```go
type AgentPermissions struct {
	Allow []string `json:"allow,omitempty"`
	Deny  []string `json:"deny,omitempty"`
}
```
AgentPermissions holds translated allow and deny rule strings for an agent.

### Functions

```go
func TranslateAgy(ir *IR, policy UnsupportedPolicy, warnOut io.Writer) (*AgentPermissions, error)
```
TranslateAgy converts an IR into Antigravity CLI (agy) permissions rules.


```go
func TranslateClaude(ir *IR, policy UnsupportedPolicy, warnOut io.Writer) (*AgentPermissions, error)
```
TranslateClaude converts an IR into Claude Code permissions rules.




### Type CommandRule
```go
type CommandRule struct {
	Deny  bool
	Name  string
	Match permissions.ActionMatch
}
```
CommandRule represents a command allow or deny rule.


### Type CompareResult
```go
type CompareResult struct {
	Target       string   `json:"target,omitempty"`
	TargetExists bool     `json:"target_exists"`
	Allow        ListDiff `json:"allow"`
	Deny         ListDiff `json:"deny"`
	Conflicts    []string `json:"conflicts,omitempty"`
}
```
CompareResult holds the comparison between existing and generated
permissions.

### Functions

```go
func Compare(doc *SettingsDoc, generated *AgentPermissions) (*CompareResult, error)
```
Compare computes the differences between doc's existing permissions and
generated.



### Methods

```go
func (r *CompareResult) Equal() bool
```
Equal reports whether existing and generated permissions match with no
conflicts.


```go
func (r *CompareResult) FormatJSON(w io.Writer) error
```
FormatJSON writes the CompareResult as indented JSON to w.


```go
func (r *CompareResult) FormatText(w io.Writer, verbose bool) error
```
FormatText writes a human-readable diff summary to w.




### Type ConflictPolicy
```go
type ConflictPolicy string
```
ConflictPolicy controls how Merge handles rules that appear in opposing
lists.

### Constants
### ConflictDenyWins, ConflictKeep, ConflictError
```go
const (
	ConflictDenyWins ConflictPolicy = "deny-wins"
	ConflictKeep     ConflictPolicy = "keep"
	ConflictError    ConflictPolicy = "error"
)
```



### Functions

```go
func ParseConflictPolicy(s string) (ConflictPolicy, error)
```
ParseConflictPolicy parses a conflict policy flag value.




### Type Diagnostic
```go
type Diagnostic struct {
	Source string
	Expr   string
	Reason string
}
```
Diagnostic records a warning or error for a rule that cannot be represented
directly in an agent's permissions format.

### Methods

```go
func (d Diagnostic) String() string
```




### Type FileRule
```go
type FileRule struct {
	Deny    bool
	Op      string // "read", "write", "exec"
	Pattern string
	IsRegex bool
}
```
FileRule represents a file read, write, or exec rule.


### Type IR
```go
type IR struct {
	Commands    []CommandRule
	Files       []FileRule
	Nets        []NetRule
	Diagnostics []Diagnostic
}
```
IR is the agent-neutral intermediate representation extracted from a
validated permissions.Config.

### Functions

```go
func ExtractIR(cfg *permissions.Config) (*IR, error)
```
ExtractIR flattens a validated permissions.Config into an IR.




### Type ListDiff
```go
type ListDiff struct {
	Added     []string `json:"added,omitempty"`
	Removed   []string `json:"removed,omitempty"`
	Unchanged []string `json:"unchanged,omitempty"`
}
```
ListDiff holds set differences for a single permission list.

### Methods

```go
func (d ListDiff) Equal() bool
```
Equal reports whether Added and Removed are both empty.




### Type LoadOptions
```go
type LoadOptions struct {
	ExpandEnv bool
	Vars      map[string]string
}
```
LoadOptions configures YAML loading and variable expansion.


### Type NetRule
```go
type NetRule struct {
	Deny  bool
	Kind  string // "domain", "domain_all", "url_prefix", "url_regex", "url_all", "ip", "port", "net_connect"
	Value string
}
```
NetRule represents a network ACL or connection rule.


### Type SettingsDoc
```go
type SettingsDoc struct {
	// contains filtered or unexported fields
}
```
SettingsDoc wraps an agent settings.json document while preserving all
unrelated top-level and nested permissions keys.

### Functions

```go
func LoadSettings(path string) (*SettingsDoc, bool, error)
```
LoadSettings reads a JSON settings file, returning an empty document with
exists=false if the file does not exist.



### Methods

```go
func (d *SettingsDoc) ExtractPermissions() (allow, ask, deny []string, err error)
```
ExtractPermissions returns the allow, ask, and deny string slices from
root["permissions"].


```go
func (d *SettingsDoc) MarshalIndent() ([]byte, error)
```
MarshalIndent encodes the document as formatted JSON with a trailing
newline.


```go
func (d *SettingsDoc) SetPermissions(allow, ask, deny []string)
```
SetPermissions updates permissions.{allow,ask,deny} in the document while
preserving all other keys in root and permissions.


```go
func (d *SettingsDoc) WriteAtomic(path string, backup bool) error
```
WriteAtomic writes the document to path atomically via a temporary file in
the same directory, optionally creating a .bak backup of an existing file.




### Type ShowResult
```go
type ShowResult struct {
	Global *ShowScopeEntry `json:"global,omitempty"`
	Local  *ShowScopeEntry `json:"local,omitempty"`
}
```
ShowResult holds the global and/or local permissions for display.

### Methods

```go
func (r *ShowResult) FormatJSON(w io.Writer) error
```
FormatJSON writes the ShowResult as indented JSON to w.


```go
func (r *ShowResult) FormatText(w io.Writer) error
```
FormatText writes a human-readable view of the permissions, tagging each
rule with [global] or [local].




### Type ShowScopeEntry
```go
type ShowScopeEntry struct {
	Path   string   `json:"path"`
	Exists bool     `json:"exists"`
	Allow  []string `json:"allow,omitempty"`
	Ask    []string `json:"ask,omitempty"`
	Deny   []string `json:"deny,omitempty"`
}
```
ShowScopeEntry holds the permissions loaded from a single config scope.

### Functions

```go
func LoadShowScope(path string) (*ShowScopeEntry, error)
```
LoadShowScope loads a settings file and extracts its permission lists.




### Type UnsupportedPolicy
```go
type UnsupportedPolicy string
```
UnsupportedPolicy controls how untranslatable cmdutil/permissions rules are
handled.

### Constants
### UnsupportedError, UnsupportedWarn, UnsupportedIgnore
```go
const (
	UnsupportedError  UnsupportedPolicy = "error"
	UnsupportedWarn   UnsupportedPolicy = "warn"
	UnsupportedIgnore UnsupportedPolicy = "ignore"
)
```



### Functions

```go
func ParseUnsupportedPolicy(s string) (UnsupportedPolicy, error)
```
ParseUnsupportedPolicy parses a string into an UnsupportedPolicy.







