# Package [cloudeng.io/ai/agents/agentsessions/localfs](https://pkg.go.dev/cloudeng.io/ai/agents/agentsessions/localfs?tab=doc)

```go
import cloudeng.io/ai/agents/agentsessions/localfs
```

Package localfs provides helpers for implementing agentsessions collectors
for agents that record their sessions in local files: a Monitor that
rediscovers sessions when those files change, a FileContents that reads a
session's contents from them using cloudeng.io/logging/pagedlog, readers for
JSON Lines files, and process and lock liveness checks.

## Constants
### MaxLineSize
```go
const MaxLineSize = 32 << 20
```
MaxLineSize is the longest line that is decoded by LatestJSONL and,
by default, by FileContents. Transcript lines can be large, e.g. a prompt
with a pasted image.



## Functions
### Func IsLockHeld
```go
func IsLockHeld(path string) (bool, error)
```
IsLockHeld probes path using fcntl(F_GETLK) without acquiring a lock.

### Func IsProcessAlive
```go
func IsProcessAlive(pid int, procStart string) bool
```
IsProcessAlive checks whether pid exists and, if procStart is non-empty,
whether its OS start time matches procStart to guard against PID reuse.

### Func LatestJSONL
```go
func LatestJSONL[T any](ctx context.Context, path string, match func(T) bool) error
```
LatestJSONL decodes the lines of path as T and calls match on each, from
newest to oldest, until match returns true. Lines that cannot be decoded,
or that are longer than 32MiB, are skipped, as is a last line that is not
yet terminated by a newline. A missing file is treated as empty.



## Types
### Type DiscoverFunc
```go
type DiscoverFunc func(ctx context.Context) ([]agentsessions.Session, []agentsessions.SourceError)
```
DiscoverFunc returns all of an agent's sessions, unfiltered, and any errors
encountered in discovering them.


### Type FileContents
```go
type FileContents struct {
	// contains filtered or unexported fields
}
```
FileContents implements agentsessions.Contents for a session whose contents
are recorded, one entry per line, in local files: a file and, optionally,
its rotated predecessors, newest first. Its positions are encoded pagedlog
cursors, which may be used by any process on the same host. It is safe for
concurrent use.

### Functions

```go
func NewFileContents(files []string, decode LineDecoder, opts ...pagedlog.Option) *FileContents
```
NewFileContents returns a FileContents for files that decodes lines with
decode. Lines longer than MaxLineSize are skipped, unless opts includes
pagedlog.WithMaxLineSize.



### Methods

```go
func (c *FileContents) Files() []string
```
Files returns the files that c reads.


```go
func (c *FileContents) Page(ctx context.Context, q agentsessions.Query) (agentsessions.EntryPage, error)
```
Page implements agentsessions.Contents. Lines that cannot be decoded are
skipped. A q.From that is not a position returned by c is an error that
wraps pagedlog.ErrInvalidCursor.




### Type IncrementalJSONL
```go
type IncrementalJSONL[T any] struct {
	// contains filtered or unexported fields
}
```
IncrementalJSONL reads the entries appended to a growing JSONL file since it
was last read, decoding each line as a T. It starts again from the beginning
of the file if the file is truncated, replaced or removed. It keeps the
position it has read to and is not safe for concurrent use.

### Functions

```go
func NewIncrementalJSONL[T any](path string) *IncrementalJSONL[T]
```
NewIncrementalJSONL creates an IncrementalJSONL for path.



### Methods

```go
func (r *IncrementalJSONL[T]) Path() string
```
Path returns the path of the JSONL file.


```go
func (r *IncrementalJSONL[T]) ReadAppended(ctx context.Context, onReset func(), onEntry func(T)) error
```
ReadAppended calls onEntry for each entry appended since the last call,
in order. If the file has been truncated, replaced or removed since then,
it first calls onReset, if not nil, and then calls onEntry for all of the
file's entries. Lines that cannot be decoded are skipped, as is a last line
that is not yet terminated by a newline, which is read once it is.




### Type LineDecoder
```go
type LineDecoder func(line []byte) (agentsessions.Entry, error)
```
LineDecoder decodes a line of a session's transcript as an Entry. It returns
pagedlog.ErrSkip for lines that are not entries, such as metadata. The line
must not be retained.


### Type Monitor
```go
type Monitor struct {
	// contains filtered or unexported fields
}
```
Monitor implements agentsessions.Collector's Subscribe and Close for an
agent whose sessions are recorded in local files. It discovers sessions,
by calling a DiscoverFunc, only while it has subscribers: when it gains
its first, it discovers the existing sessions before sending them,
and then watches the files and directories returned by a paths function,
rediscovering sessions when they change and periodically, until it loses its
last subscriber. Discovery is never run concurrently.

### Functions

```go
func NewMonitor(discover DiscoverFunc, paths func() []string, opts ...Option) *Monitor
```
NewMonitor returns a Monitor that calls discover to discover sessions and
watches the paths returned by paths, which is called before each discovery
so that paths that have been created since are watched.



### Methods

```go
func (m *Monitor) Close() error
```
Close implements agentsessions.Collector.


```go
func (m *Monitor) Subscribe(ctx context.Context, f agentsessions.Filter) (agentsessions.Subscription, error)
```
Subscribe implements agentsessions.Collector.




### Type Option
```go
type Option func(*options)
```
Option configures a Monitor.

### Functions

```go
func WithCapacity(n int) Option
```
WithCapacity sets the number of changes buffered for each subscription,
see agentsessions.Publisher.Subscribe.


```go
func WithDebounce(d time.Duration) Option
```
WithDebounce sets how long a Monitor waits for file system events to stop
before it rediscovers sessions (default 250ms).


```go
func WithRescanInterval(d time.Duration) Option
```
WithRescanInterval sets how often a Monitor rediscovers sessions in the
absence of file system events (default 30s).







