# Package [cloudeng.io/ai/agents/agentsessions/agy](https://pkg.go.dev/cloudeng.io/ai/agents/agentsessions/agy?tab=doc)

```go
import cloudeng.io/ai/agents/agentsessions/agy
```

Package agy implements agentsessions.Collector for Antigravity (agy).

## Constants
### SurfaceCLI, SurfaceVSCode, SurfaceApp
```go
const (
	SurfaceCLI    agentsessions.Surface = "cli"
	SurfaceVSCode agentsessions.Surface = "vscode"
	SurfaceApp    agentsessions.Surface = "app"
)
```
Surfaces supported by Antigravity.

### AgentName
```go
const AgentName = "agy"
```
AgentName is the identifier returned by Collector.Name.



## Functions
### Func DecodeTranscriptLine
```go
func DecodeTranscriptLine(line []byte) (agentsessions.Entry, error)
```
DecodeTranscriptLine decodes a line of an Antigravity transcript as
an agentsessions.Entry, for use with localfs.FileContents. It returns
pagedlog.ErrSkip for checkpoints, conversation history summaries and lines
with no content.

### Func DefaultDataDirs
```go
func DefaultDataDirs() ([]string, error)
```
DefaultDataDirs returns the commonly used Antigravity data directories under
~/.gemini.

### Func NewCollector
```go
func NewCollector(_ context.Context, args ...any) (agentsessions.Collector, error)
```
NewCollector is a cmdutil/registry factory for agentsessions.Register.
It creates a Collector for the data directories given as string arguments,
or for the default data directories if there are none.



## Types
### Type Collector
```go
type Collector struct {
	// contains filtered or unexported fields
}
```
Collector reads Antigravity (agy) history, presence locks, daemon hubs,
and transcripts. It discovers sessions, and watches the files for changes,
only while it has subscribers.

### Functions

```go
func New(dataDirs ...string) (*Collector, error)
```
New creates a Collector for the given data directories (defaulting to
DefaultDataDirs()).


```go
func NewWithOptions(dataDirs []string, opts []localfs.Option) (*Collector, error)
```
NewWithOptions is like New, but configures the Collector with opts.



### Methods

```go
func (c *Collector) Close() error
```
Close implements agentsessions.Collector.


```go
func (c *Collector) Name() string
```
Name returns AgentName ("agy").


```go
func (c *Collector) Subscribe(ctx context.Context, f agentsessions.Filter) (agentsessions.Subscription, error)
```
Subscribe implements agentsessions.Collector.


```go
func (c *Collector) Surfaces() []agentsessions.Surface
```
Surfaces returns the surfaces configured for this collector.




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
	// Transcript is the path of the session's transcript, if it has one.
	// Daemon hub sessions do not.
	Transcript string
}
```
Session represents an Antigravity (agy) session.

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
Contents returns the contents of the session's transcript, if it has
one, and agentsessions.NoContents otherwise. ContentsID implements
agentsessions.ContentsIdentifier: it returns the path of the session's
transcript, or "" if there is none.


```go
func (s Session) MarshalJSON() ([]byte, error)
```
MarshalJSON encodes the Antigravity session as JSON.


```go
func (s Session) Prompt() (text, dir string, at time.Time)
```


```go
func (s Session) State() (state string, running bool, started, ended time.Time)
```







