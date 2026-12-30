# Package [cloudeng.io/ai/agents/agentperms](https://pkg.go.dev/cloudeng.io/ai/agents/agentperms?tab=doc)

```go
import cloudeng.io/ai/agents/agentperms
```

Package agentperms provides a common permissions IR, YAML loader, settings
document helpers, and an Agent interface implemented by per-agent packages.

## Functions
### Func ApplySandbox
```go
func ApplySandbox(doc, globalDoc *SettingsDoc, spec SandboxSpec, generated *AgentPermissions, replace bool, policy ConflictPolicy, warnOut io.Writer) error
```
ApplySandbox applies the generated sandbox settings to doc, which is
unchanged if there are none. List items already present in globalDoc,
when it is non-nil, are omitted.

If replace is true the settings are overwritten, and lists that are
not in generated are removed. Otherwise lists are combined, and policy
determines what happens to a value that would loosen the one in effect:
ConflictDenyWins leaves it as is, ConflictError returns an error and
ConflictKeep applies it. An empty policy means ConflictDenyWins.

### Func CanMatch
```go
func CanMatch(re *syntax.Regexp, chars string) bool
```
CanMatch reports whether re can match any of the characters in chars.

### Func DedupSorted
```go
func DedupSorted(in []string) []string
```
DedupSorted returns a sorted, deduplicated copy of in.

### Func FindRepoRelative
```go
func FindRepoRelative(rel string) string
```
FindRepoRelative returns the path of rel in the current working directory or
the nearest of its ancestors that contains it, stopping at the root of the
enclosing git repository (a directory containing .git). If rel is not found,
it returns rel joined to the repository root, or rel itself if the working
directory is not within a git repository.

### Func FormatGeneratedJSONDocs
```go
func FormatGeneratedJSONDocs(w io.Writer, docs ...*SettingsDoc) error
```
FormatGeneratedJSONDocs writes one or more SettingsDocs as indented JSON.

### Func FormatGeneratedText
```go
func FormatGeneratedText(w io.Writer, generated *AgentPermissions) error
```
FormatGeneratedText writes translated agent permissions in human-readable
form.

### Func FormatUnified
```go
func FormatUnified(w io.Writer, global, local *ShowScopeEntry, generated *AgentPermissions) error
```
FormatUnified writes a line-oriented unified diff of the existing vs
generated permissions JSON objects.

### Func Merge
```go
func Merge(doc *SettingsDoc, generated *AgentPermissions, policy ConflictPolicy, warnOut io.Writer) error
```
Merge combines generated permissions into doc according to policy,
see MergeWithGlobal.

### Func MergeTrustedWorkspaces
```go
func MergeTrustedWorkspaces(doc, globalDoc *SettingsDoc, generated *AgentPermissions, policy ConflictPolicy, warnOut io.Writer) error
```
MergeTrustedWorkspaces merges the generated trusted workspaces into doc's
top-level trustedWorkspaces list, omitting any already present in globalDoc
when it is non-nil. Workspaces negated by !trusted_workspace are handled
according to policy: ConflictDenyWins removes them, ConflictError returns an
error and ConflictKeep leaves existing entries as they are. An empty policy
means ConflictDenyWins.

### Func MergeWithGlobal
```go
func MergeWithGlobal(doc, globalDoc *SettingsDoc, generated *AgentPermissions, policy ConflictPolicy, warnOut io.Writer) error
```
MergeWithGlobal combines generated permissions into doc while consulting
globalDoc (when non-nil) to avoid duplicating global rules and to surface
conflicts with global permissions. An empty policy means ConflictDenyWins.

### Func Names
```go
func Names() []string
```
Names returns the sorted names of all registered Agents.

### Func Register
```go
func Register(name string, factory registry.New[Agent])
```
Register registers a factory for the Agent with the given name. Agent
packages do not register themselves: applications call Register, once per
agent, for the agents they support so that they only link those agents'
implementations.

### Func Replace
```go
func Replace(doc *SettingsDoc, generated *AgentPermissions, clearAsk bool) error
```
Replace overwrites doc's allow and deny lists with generated. The ask
list is also overwritten if generated has ask rules or clearAsk is true,
otherwise it is preserved.

### Func ReplaceTrustedWorkspaces
```go
func ReplaceTrustedWorkspaces(doc, globalDoc *SettingsDoc, generated *AgentPermissions) error
```
ReplaceTrustedWorkspaces replaces doc's top-level trustedWorkspaces
list with the generated trusted workspaces that are not negated by
!trusted_workspace and, when globalDoc is non-nil, not already present in
it. doc is unchanged if generated has no trusted_workspace rules.

### Func ReplaceWithGlobal
```go
func ReplaceWithGlobal(doc, globalDoc *SettingsDoc, generated *AgentPermissions, clearAsk bool, warnOut io.Writer) error
```
ReplaceWithGlobal is like Replace but omits rules already present in
globalDoc when globalDoc is non-nil.

### Func ReportDiagnostics
```go
func ReportDiagnostics(diags []Diagnostic, policy UnsupportedPolicy, warnOut io.Writer) error
```
ReportDiagnostics emits warnings or returns an error according to policy.

### Func ToSet
```go
func ToSet(items []string) map[string]bool
```
ToSet returns a set containing items.

### Func TranslateTrustedWorkspaces
```go
func TranslateTrustedWorkspaces(rules []TrustedRule, out *AgentPermissions) error
```
TranslateTrustedWorkspaces normalizes trusted workspace paths into out.

### Func Warnf
```go
func Warnf(w io.Writer, format string, args ...any)
```
Warnf writes a formatted message to w if it is non-nil.

### Func WriteOrPrint
```go
func WriteOrPrint(doc *SettingsDoc, target string, dryRun, backup bool, out io.Writer) error
```
WriteOrPrint writes doc atomically to target, or prints formatted JSON to
out when dryRun is true. A nil out means os.Stdout.



## Types
### Type Agent
```go
type Agent interface {
	// Name returns the CLI/config identifier for the agent.
	Name() string

	// ResolvePaths returns the default global, local, and optional state paths.
	ResolvePaths() (ScopeTargets, error)

	// Translate converts the shared IR into agent-specific permissions,
	// trusted workspaces, and sandbox settings.
	Translate(ir *IR, policy UnsupportedPolicy, warnOut io.Writer) (*AgentPermissions, error)

	// Merge merges generated permissions into the target scope(s).
	Merge(targets ScopeTargets, generated *AgentPermissions, opts ApplyOptions) error

	// Replace replaces managed permissions in the target scope(s).
	Replace(targets ScopeTargets, generated *AgentPermissions, opts ApplyOptions) error

	// LoadScope loads a settings file (and optional statePath for global scope)
	// for display and drift analysis.
	LoadScope(path, statePath string) (*ShowScopeEntry, error)

	// FormatGeneratedJSON writes translated permissions as indented JSON.
	FormatGeneratedJSON(w io.Writer, generated *AgentPermissions) error
}
```
Agent defines the common interface implemented by every agent permissions
backend.

### Functions

```go
func New(ctx context.Context, name string, args ...any) (Agent, error)
```
New creates the Agent registered under name, passing args to its factory.
The error wraps registry.ErrUnknownKey if no agent is registered under name.




### Type AgentPermissions
```go
type AgentPermissions struct {
	Allow               []string        `json:"allow,omitempty"`
	Ask                 []string        `json:"ask,omitempty"`
	Deny                []string        `json:"deny,omitempty"`
	TrustedWorkspaces   []string        `json:"trustedWorkspaces,omitempty"`
	UntrustedWorkspaces []string        `json:"-"`
	Sandbox             SandboxSettings `json:"sandbox,omitempty"`
}
```
AgentPermissions holds translated allow, ask, and deny rule strings for an
agent.

### Methods

```go
func (p *AgentPermissions) Add(mode RuleMode, rule string)
```
Add appends rule to the slice corresponding to mode.


```go
func (p *AgentPermissions) Finalize()
```
Finalize deduplicates and sorts all rule lists.




### Type AnalyzeResult
```go
type AnalyzeResult struct {
	Global      *ShowScopeEntry `json:"global,omitempty"`
	Local       *ShowScopeEntry `json:"local,omitempty"`
	InAgentOnly RuleGroup       `json:"in_agent_only"`
	InYAMLOnly  RuleGroup       `json:"in_yaml_only"`
	InBoth      RuleGroup       `json:"in_both,omitempty"`
	Conflicts   []string        `json:"conflicts,omitempty"`
	// contains filtered or unexported fields
}
```
AnalyzeResult holds the two-way analysis between agent permissions and YAML
permissions.

### Functions

```go
func AnalyzeScopes(global, local *ShowScopeEntry, generated *AgentPermissions) *AnalyzeResult
```
AnalyzeScopes analyzes the combined permissions from global and/or local
against generated YAML permissions, tracking which scope each existing rule
came from.



### Methods

```go
func (r *AnalyzeResult) Equal() bool
```
Equal reports whether agent and YAML permissions match with no conflicts.


```go
func (r *AnalyzeResult) FormatJSON(w io.Writer) error
```
FormatJSON writes the AnalyzeResult as indented JSON to w.


```go
func (r *AnalyzeResult) FormatText(w io.Writer, verbose bool) error
```
FormatText writes a human-readable two-way analysis to w.




### Type ApplyOptions
```go
type ApplyOptions struct {
	GlobalOnly     bool
	LocalOnly      bool
	DryRun         bool
	Backup         bool
	ClearAsk       bool
	ConflictPolicy ConflictPolicy
	Stdout         io.Writer
	WarnOut        io.Writer
}
```
ApplyOptions controls Merge and Replace operations. The zero value is safe
to use: an empty ConflictPolicy means ConflictDenyWins, and nil writers mean
that dry-run output goes to os.Stdout and warnings are discarded.


### Type BrowserRule
```go
type BrowserRule struct {
	Mode   RuleMode
	Kind   string // "execute_url" or "download_url"
	Target string
}
```
BrowserRule represents a browser execute_url or download_url rule.


### Type CommandPattern
```go
type CommandPattern struct {
	Words []PatternWord
	// Exact is true if no further tokens are allowed.
	Exact bool
	// Partial is true if the last word need only match the start of a token.
	Partial bool
}
```
CommandPattern is a command match expressed as a sequence of leading tokens.

### Functions

```go
func ParseActionMatch(m permissions.ActionMatch) (CommandPattern, error)
```
ParseActionMatch parses an ActionMatch into a CommandPattern.




### Type CommandRule
```go
type CommandRule struct {
	Mode  RuleMode
	Name  string
	Match permissions.ActionMatch
}
```
CommandRule represents a command allow, ask, or deny rule.


### Type Config
```go
type Config struct {
	permissions.Config `yaml:",inline"`
	Ask                []permissions.ActionSpec `yaml:"ask,omitempty" json:"ask,omitempty"`
	MCP                RuleLists                `yaml:"mcp,omitempty" json:"mcp,omitempty"`
	Web                WebConfig                `yaml:"web,omitempty" json:"web,omitempty"`
	Sandbox            map[string]yaml.Node     `yaml:"sandbox,omitempty" json:"sandbox,omitempty"`
}
```
Config extends permissions.Config with ask, mcp, web, and sandbox blocks.

### Functions

```go
func Load(ctx context.Context, files []string, opts LoadOptions) (*Config, error)
```
Load parses one or more cmdutil/permissions YAML files (plus optional ask
blocks) and validates them via Config.Compile.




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



### Methods

```go
func (p ConflictPolicy) Normalize() (ConflictPolicy, error)
```
Normalize returns the policy to apply for p: ConflictDenyWins if p is empty,
p itself if it is valid, and an error otherwise.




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
	Mode    RuleMode
	Op      string // "read", "write", "exec"
	Pattern string
	IsRegex bool
}
```
FileRule represents a file read, write, or exec rule.


### Type IR
```go
type IR struct {
	Commands     []CommandRule
	Files        []FileRule
	Nets         []NetRule
	Trusted      []TrustedRule
	MCP          []MCPRule
	WebSearch    []RuleMode
	BrowserRules []BrowserRule
	Sandbox      map[string]yaml.Node
	Diagnostics  []Diagnostic
}
```
IR is the agent-neutral intermediate representation extracted from a
validated permissions.Config.

### Functions

```go
func ExtractIR(cfg *Config) (*IR, error)
```
ExtractIR flattens a validated Config into an IR.



### Methods

```go
func (ir *IR) DecodeSandbox(agent string, dst any) (bool, error)
```
DecodeSandbox decodes the raw YAML node for agent's sandbox configuration
into dst using strict field checking. It returns (false, nil) if no sandbox
section is configured for agent.




### Type LoadOptions
```go
type LoadOptions struct {
	ExpandEnv   bool
	Vars        map[string]string
	ListVars    map[string][]string
	BuiltinYAML []byte
}
```
LoadOptions configures YAML loading and variable expansion.


### Type MCPRule
```go
type MCPRule struct {
	Mode   RuleMode
	Server string
	Tool   string
}
```
MCPRule represents an MCP server/tool allow, ask, or deny rule.


### Type NetRule
```go
type NetRule struct {
	Mode  RuleMode
	Kind  string // "domain", "domain_all", "url_prefix", "url_regex", "url_all", "ip", "port", "net_connect"
	Value string
}
```
NetRule represents a network ACL or connection rule.


### Type PatternWord
```go
type PatternWord struct {
	Lit   string // the literal token, if IsLit.
	RE    string // a regular expression for the whole token.
	IsLit bool
	// contains filtered or unexported fields
}
```
PatternWord is one token of a command pattern.

### Methods

```go
func (w PatternWord) Node() *syntax.Regexp
```
Node returns the parsed syntax tree for this token.




### Type RuleGroup
```go
type RuleGroup struct {
	Allow             []string `json:"allow,omitempty"`
	Ask               []string `json:"ask,omitempty"`
	Deny              []string `json:"deny,omitempty"`
	TrustedWorkspaces []string `json:"trustedWorkspaces,omitempty"`
	Sandbox           []string `json:"sandbox,omitempty"`
}
```
RuleGroup holds the rules and sandbox settings for an analyze direction.

### Methods

```go
func (g RuleGroup) Empty() bool
```
Empty reports whether every list in g is empty.




### Type RuleLists
```go
type RuleLists struct {
	Allow []string `yaml:"allow,omitempty" json:"allow,omitempty"`
	Ask   []string `yaml:"ask,omitempty" json:"ask,omitempty"`
	Deny  []string `yaml:"deny,omitempty" json:"deny,omitempty"`
}
```
RuleLists defines allow, ask, and deny entries.


### Type RuleMode
```go
type RuleMode int
```
RuleMode identifies whether a rule belongs to allow, ask, or deny.

### Constants
### ModeAllow, ModeAsk, ModeDeny
```go
const (
	ModeAllow RuleMode = iota
	ModeAsk
	ModeDeny
)
```




### Type SandboxSetting
```go
type SandboxSetting struct {
	Key   string
	Value any
}
```
SandboxSetting is a single setting in an agent's settings file. Key is a
dotted path and Value is a bool, a string or a []string.


### Type SandboxSettings
```go
type SandboxSettings []SandboxSetting
```
SandboxSettings is an ordered set of sandbox settings.

### Functions

```go
func AppendBoolSandbox(ss SandboxSettings, key string, v *bool) SandboxSettings
```
AppendBoolSandbox appends a boolean sandbox setting if v is non-nil.



### Methods

```go
func (ss SandboxSettings) Entries() []string
```
Entries returns one 'key: value' string per scalar setting and per list
item.


```go
func (ss SandboxSettings) MarshalJSON() ([]byte, error)
```
MarshalJSON encodes the settings as an object keyed by dotted path, omitting
empty lists.




### Type SandboxSpec
```go
type SandboxSpec struct {
	// Keys lists the dotted-path setting keys managed for the agent.
	Keys []string
	// Scalars maps each non-list setting key to its permitted values, ordered
	// from strictest to loosest.
	Scalars map[string][]any
}
```
SandboxSpec describes the sandbox settings managed for a specific agent.


### Type ScopeTargets
```go
type ScopeTargets struct {
	GlobalPath string
	LocalPath  string
	StatePath  string // optional extra state file
}
```
ScopeTargets holds the resolved config and optional state file paths for an
agent.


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
func BuildGeneratedDoc(spec SandboxSpec, generated *AgentPermissions) (*SettingsDoc, error)
```
BuildGeneratedDoc constructs a SettingsDoc containing the translated
permissions and sandbox settings for an agent.


```go
func LoadSettings(path string) (*SettingsDoc, bool, error)
```
LoadSettings reads a JSON settings file, returning an empty document with
exists=false if the file does not exist.


```go
func NewSettingsDoc() *SettingsDoc
```
NewSettingsDoc returns an empty SettingsDoc.


```go
func ResolveWriteDocs(globalOnly, localOnly bool, globalPath, localPath string) (target string, targetDoc, globalDoc *SettingsDoc, err error)
```
ResolveWriteDocs loads the target settings document (global if globalOnly,
otherwise local) and optional globalDoc for conflict/dedup checking.



### Methods

```go
func (d *SettingsDoc) ExtractPermissions() (allow, ask, deny []string, err error)
```
ExtractPermissions returns the allow, ask, and deny string slices from
root["permissions"].


```go
func (d *SettingsDoc) ExtractSandbox(spec SandboxSpec) (SandboxSettings, error)
```
ExtractSandbox returns the sandbox settings that are managed by spec and
present in the document.


```go
func (d *SettingsDoc) ExtractTrustedWorkspaces() ([]string, error)
```
ExtractTrustedWorkspaces returns the top-level trustedWorkspaces list from
root.


```go
func (d *SettingsDoc) MarshalIndent() ([]byte, error)
```
MarshalIndent encodes the document as formatted JSON with a trailing
newline.


```go
func (d *SettingsDoc) Root() map[string]any
```
Root returns the underlying JSON object map of the document.


```go
func (d *SettingsDoc) SetPermissions(allow, ask, deny []string)
```
SetPermissions updates permissions.{allow,ask,deny} in the document while
preserving all other keys in root and permissions.


```go
func (d *SettingsDoc) SetTrustedWorkspaces(paths []string)
```
SetTrustedWorkspaces updates or removes top-level trustedWorkspaces in root.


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
	Path              string          `json:"path"`
	Exists            bool            `json:"exists"`
	Allow             []string        `json:"allow,omitempty"`
	Ask               []string        `json:"ask,omitempty"`
	Deny              []string        `json:"deny,omitempty"`
	TrustedWorkspaces []string        `json:"trustedWorkspaces,omitempty"`
	Sandbox           SandboxSettings `json:"sandbox,omitempty"`
}
```
ShowScopeEntry holds the permissions loaded from a single config scope.

### Functions

```go
func LoadShowScope(path string, spec SandboxSpec) (*ShowScopeEntry, error)
```
LoadShowScope loads a settings file using spec and extracts its permission
lists and sandbox settings.




### Type TrustedRule
```go
type TrustedRule struct {
	Deny bool
	Path string
}
```
TrustedRule represents a trusted_workspace path rule.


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




### Type WebConfig
```go
type WebConfig struct {
	Search      string    `yaml:"search,omitempty" json:"search,omitempty"`
	ExecuteURL  RuleLists `yaml:"execute_url,omitempty" json:"execute_url,omitempty"`
	DownloadURL RuleLists `yaml:"download_url,omitempty" json:"download_url,omitempty"`
}
```
WebConfig defines web search and browser URL rules.





