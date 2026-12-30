# Package [cloudeng.io/ai/agents/agentsessions/claude](https://pkg.go.dev/cloudeng.io/ai/agents/agentsessions/claude?tab=doc)

```go
import cloudeng.io/ai/agents/agentsessions/claude
```

Package claude implements agentsessions.Collector for Claude Code.

## Constants
### SurfaceCLI, SurfaceVSCode
```go
const (
	SurfaceCLI    agentsessions.Surface = "cli"
	SurfaceVSCode agentsessions.Surface = "vscode"
)
```
Surfaces supported by Claude Code.

### AgentName
```go
const AgentName = "claude"
```
AgentName is the identifier returned by Collector.Name.



## Functions
### Func DecodeTranscriptLine
```go
func DecodeTranscriptLine(line []byte) (agentsessions.Entry, error)
```
DecodeTranscriptLine decodes a line of a Claude Code transcript as an
agentsessions.Entry, for use with localfs.FileContents. It returns
pagedlog.ErrSkip for lines that record neither a message nor a tool call or
result, such as metadata and API request records.

### Func DefaultDataDirs
```go
func DefaultDataDirs() ([]string, error)
```
DefaultDataDirs returns the commonly used Claude Code data directories.

### Func NewCollector
```go
func NewCollector(_ context.Context, args ...any) (agentsessions.Collector, error)
```
NewCollector is a cmdutil/registry factory for agentsessions.Register.
It creates a Collector rooted at the first string argument, if any, or at
the default data directory.



## Types
### Type Collector
```go
type Collector struct {
	// contains filtered or unexported fields
}
```
Collector reads Claude Code session, history, and transcript files.
It discovers sessions, and watches the files for changes, only while it has
subscribers.

### Functions

```go
func New(baseDir string, opts ...localfs.Option) (*Collector, error)
```
New creates a Collector rooted at baseDir (defaulting to DefaultDataDirs()),
configured with opts.



### Methods

```go
func (c *Collector) Close() error
```
Close implements agentsessions.Collector.


```go
func (c *Collector) Name() string
```
Name returns AgentName ("claude").


```go
func (c *Collector) Subscribe(ctx context.Context, f agentsessions.Filter) (agentsessions.Subscription, error)
```
Subscribe implements agentsessions.Collector.


```go
func (c *Collector) Surfaces() []agentsessions.Surface
```
Surfaces returns the surfaces supported by Claude Code.




### Type Session
```go
type Session struct {
	ID         string
	PID        int
	StateVal   string
	Surface    agentsessions.Surface
	WorkingDir string
	LastPrompt string
	PromptTime time.Time
	StartedAt  time.Time
	EndedAt    time.Time
	Version    string
	// Transcript is the path of the session's transcript, if known.
	Transcript string
}
```
Session represents a Claude Code session.

### Methods

```go
func (s Session) Agent() (name, id, version string, surface agentsessions.Surface, pid int)
```


```go
func (s Session) Contents() agentsessions.Contents
```


```go
func (s Session) ContentsID() string
```
Contents returns the contents of the session's transcript, if it is
known, and agentsessions.NoContents otherwise. ContentsID implements
agentsessions.ContentsIdentifier: it returns the path of the session's
transcript, or "" if there is none.


```go
func (s Session) MarshalJSON() ([]byte, error)
```
MarshalJSON encodes the Claude Code session as JSON.


```go
func (s Session) Prompt() (text, dir string, at time.Time)
```


```go
func (s Session) State() (state string, running bool, started, ended time.Time)
```







