# Package [cloudeng.io/ai/agents/agentsessions](https://pkg.go.dev/cloudeng.io/ai/agents/agentsessions?tab=doc)

```go
import cloudeng.io/ai/agents/agentsessions
```

Package agentsessions defines generic interfaces and shared types for
discovering, describing, filtering and following AI coding agent sessions,
and for reading their contents.

A Collector discovers the sessions of one agent and publishes them
to subscribers: a new Subscription is sent every existing session,
then a Synced event, and then an event for every session that is added,
changes, ends or is removed. How a collector discovers sessions is up to it;
the package makes no assumption that they are recorded in local files.
Publisher implements the subscription side for collectors that can describe
the sessions they know of, and Merge and Collect combine the sessions of
several collectors.

The contents of a session, i.e. its prompts, responses and tool calls,
are read a page at a time, newest or oldest first, via Contents.

## Constants
### StateBusy, StateIdle, StateActive, StateEnded
```go
const (
	StateBusy   = "busy"
	StateIdle   = "idle"
	StateActive = "active"
	StateEnded  = "ended"
)
```
Session states.

### DefaultPageSize
```go
const DefaultPageSize = 100
```
DefaultPageSize is the number of entries returned when Query.Limit is not
positive.



## Variables
### ErrClosed
```go
ErrClosed = errors.New("agentsessions: closed")

```
ErrClosed is returned when subscribing to a closed Publisher or Collector.

### ErrNoContents
```go
ErrNoContents = errors.New("agentsessions: session contents are not available")

```
ErrNoContents is returned by Contents for sessions whose contents are not
available.



## Functions
### Func ContentsID
```go
func ContentsID(s Session) string
```
ContentsID returns s's ContentsID if it implements ContentsIdentifier,
and "" otherwise.

### Func EarliestTime
```go
func EarliestTime(a, b time.Time) time.Time
```
EarliestTime returns the earlier of a and b, ignoring zero times.

### Func Equal
```go
func Equal(a, b Session) bool
```
Equal reports whether a and b describe the same session in the same state,
i.e. whether they are for the same Key, return the same values from Agent,
State and Prompt and have the same ContentsID.

### Func Excludes
```go
func Excludes(c Collector, f Filter) bool
```
Excludes reports whether f excludes all of c's sessions because it selects
other agents, or only surfaces that c does not support. A collector can use
it to avoid discovering sessions for a subscription that would match none of
them, returning NoSessions instead.

### Func Iterate
```go
func Iterate(ctx context.Context, c Contents, q Query) iter.Seq2[Entry, error]
```
Iterate returns an iterator over all of the entries of c selected by
q.Filter, in the direction q.Direction, starting at q.From and reading
q.Limit entries at a time. It stops at the first error, which it yields.

### Func LatestTime
```go
func LatestTime(a, b time.Time) time.Time
```
LatestTime returns the later of a and b, ignoring zero times.

### Func MatchesFilter
```go
func MatchesFilter(s Session, f Filter, now time.Time) bool
```
MatchesFilter reports whether s satisfies f at time now. Active sessions are
always retained regardless of Since.

### Func Names
```go
func Names() []string
```
Names returns the sorted names of all registered Collectors.

### Func NormalizeSpaces
```go
func NormalizeSpaces(s string) string
```
NormalizeSpaces collapses runs of whitespace into single spaces.

### Func Register
```go
func Register(name string, factory registry.New[Collector])
```
Register registers a factory for the Collector with the given name.
Collector packages do not register themselves: applications call Register,
once per agent, for the agents they support so that they only link those
agents' implementations.

### Func SortSessions
```go
func SortSessions(sessions []Session)
```
SortSessions sorts sessions newest first, breaking ties by agent and session
ID.

### Func SupportsAny
```go
func SupportsAny(c Collector, wanted []Surface) bool
```
SupportsAny reports whether c supports at least one of the wanted surfaces.
It returns true if wanted is empty.

### Func TruncateRunes
```go
func TruncateRunes(s string, maxLen int) string
```
TruncateRunes truncates s to at most maxLen runes, appending an ellipsis if
truncated.



## Types
### Type Collector
```go
type Collector interface {
	// Name returns the CLI/config identifier for the agent.
	Name() string
	// Surfaces returns the surfaces that this collector can collect over.
	Surfaces() []Surface
	// Subscribe returns a Subscription to the sessions that match f, which
	// is sent an Existing event for every session that matches f when it is
	// created, then a Synced event, and then events for the sessions that
	// are added, change, end or are removed. The collector is responsible
	// for all filtering, including f.Agents and f.Surfaces. The
	// subscription ends when ctx is cancelled, it is closed, or the
	// collector is closed.
	Subscribe(ctx context.Context, f Filter) (Subscription, error)
	// Close releases the collector's resources and ends its subscriptions.
	Close() error
}
```
Collector discovers the sessions of a single AI coding agent and publishes
them to its subscribers. Its methods may be called concurrently.

### Functions

```go
func New(ctx context.Context, name string, args ...any) (Collector, error)
```
New creates the Collector registered under name, passing args to its
factory. The error wraps registry.ErrUnknownKey if no collector is
registered under name.




### Type Contents
```go
type Contents interface {
	// Page returns the page of entries specified by q.
	Page(ctx context.Context, q Query) (EntryPage, error)
}
```
Contents provides paged access to a session's contents.


### Type ContentsIdentifier
```go
type ContentsIdentifier interface {
	ContentsID() string
}
```
ContentsIdentifier may be implemented by a Session to identify where its
contents come from, e.g. the path of a transcript file. Equal compares
ContentsID values so that a session whose contents move, or become
available, is reported as changed even if nothing else about it has.


### Type Direction
```go
type Direction int
```
Direction is the direction in which contents are read.

### Constants
### Backward, Forward
```go
const (
	// Backward reads newest entries first.
	Backward Direction = iota
	// Forward reads oldest entries first.
	Forward
)
```




### Type Entry
```go
type Entry struct {
	Kind EntryKind `json:"kind"`
	Time time.Time `json:"time,omitzero"`
	Text string    `json:"text"`
}
```
Entry is a single item in a session's contents.


### Type EntryFilter
```go
type EntryFilter struct {
	// Kinds, if not empty, selects only entries of these kinds.
	Kinds []EntryKind
	// Since and Until, if not zero, select only entries at or after Since
	// and before Until. Entries with no time are not selected by either.
	Since, Until time.Time
	// Contains, if not empty, selects only entries whose text contains it,
	// ignoring case.
	Contains string
}
```
EntryFilter selects entries. The zero value selects all entries.

### Methods

```go
func (f EntryFilter) Matcher() func(Entry) bool
```
Matcher returns a function that reports whether an entry is selected by f.




### Type EntryKind
```go
type EntryKind int
```
EntryKind identifies the kind of an Entry in a session's contents.

### Constants
### EntryOther, EntryPrompt, EntryResponse, EntryThinking, EntryToolCall, EntryToolResult, EntrySystem
```go
const (
	EntryOther      EntryKind = iota // anything not covered below
	EntryPrompt                      // a prompt from the user
	EntryResponse                    // a response from the agent
	EntryThinking                    // the agent's reasoning
	EntryToolCall                    // a tool call made by the agent
	EntryToolResult                  // the result of a tool call
	EntrySystem                      // a system message or error
)
```
Entry kinds.



### Methods

```go
func (k EntryKind) MarshalText() ([]byte, error)
```
MarshalText implements encoding.TextMarshaler.


```go
func (k EntryKind) String() string
```
String implements fmt.Stringer.


```go
func (k *EntryKind) UnmarshalText(text []byte) error
```
UnmarshalText implements encoding.TextUnmarshaler. Unrecognised names are
decoded as EntryOther.




### Type EntryPage
```go
type EntryPage struct {
	Entries []Entry `json:"entries"`
	// Next is where to continue reading from, in the same direction. When
	// reading forwards it may be set when HasMore is false, so that entries
	// added later can be read from it.
	Next Position `json:"next,omitempty"`
	// HasMore reports whether there may be more entries in the direction read.
	HasMore bool `json:"hasMore"`
	// Reset reports that the position read from no longer exists, e.g.
	// because the contents were rewritten, and that reading restarted from
	// the oldest entry.
	Reset bool `json:"reset,omitempty"`
}
```
EntryPage is a page of a session's contents, in the order read.


### Type Event
```go
type Event struct {
	Kind EventKind
	// Session is set for all kinds but Synced and Errors.
	Session Session
	// Errors is set for Errors events.
	Errors []SourceError
}
```
Event is sent to a Subscription.


### Type EventKind
```go
type EventKind int
```
EventKind identifies the kind of an Event.

### Constants
### Existing, Synced, Added, Changed, Ended, Removed, Errors
```go
const (
	// Existing is sent for every matching session when a subscription is
	// created, or when it is resynchronized.
	Existing EventKind = iota
	// Synced is sent once all of the Existing events have been sent.
	Synced
	// Added is sent for a session that has been created, or that now matches.
	Added
	// Changed is sent for a session whose state or prompt has changed.
	Changed
	// Ended is sent for a session that has ended.
	Ended
	// Removed is sent for a session that no longer exists, or no longer
	// matches.
	Removed
	// Errors is sent with the errors encountered by the collector whenever
	// they change; Event.Errors replaces those sent previously.
	Errors
)
```
Event kinds. The kinds describe changes as seen by a subscriber, i.e.
to the sessions that match its filter: a session that changes so that
it matches is Added, and one that changes so that it no longer matches,
such as one that ends when ended sessions are not wanted, is Removed.



### Methods

```go
func (k EventKind) String() string
```
String implements fmt.Stringer.




### Type Filter
```go
type Filter struct {
	Agents       []string
	Surfaces     []Surface
	IncludeEnded bool
	Since        time.Duration
	Started      flags.TimeInterval
	Ended        flags.TimeInterval
}
```
Filter controls which sessions are included in output.


### Type Key
```go
type Key struct {
	Agent string
	ID    string
}
```
Key identifies a session: session IDs are unique to an agent.

### Functions

```go
func KeyOf(s Session) Key
```
KeyOf returns the Key for s.




### Type NoContents
```go
type NoContents struct{}
```
NoContents is a Contents for sessions whose contents are not available:
its Page returns ErrNoContents.

### Methods

```go
func (NoContents) Page(context.Context, Query) (EntryPage, error)
```
Page implements Contents.




### Type Position
```go
type Position string
```
Position is an opaque position in a session's contents, as returned in
EntryPage.Next. It is a string so that it can be handed to and returned by
the clients of an API, as a page token for example; it is meaningful only to
the Contents that returned it, which must not trust it. The empty Position
refers to the newest end of the contents when reading backwards and to the
oldest when reading forwards.


### Type Publisher
```go
type Publisher struct {
	// contains filtered or unexported fields
}
```
Publisher maintains the current set of a collector's sessions, and of
the errors it has encountered, and implements subscriptions to them:
a collector that can describe the sessions it knows of, whenever it learns
of a change to them, can implement Collector.Subscribe using a Publisher.
It makes no assumption as to how the collector discovers its sessions.

A Publisher compares the sessions it is given with those it holds
to determine which have been added, changed, ended or removed. Each
subscription applies its own filter to these changes, so that the events it
sends describe the sessions that match its filter, see EventKind.

### Functions

```go
func NewPublisher(opts ...PublisherOption) *Publisher
```
NewPublisher returns a new Publisher.



### Methods

```go
func (p *Publisher) Close() error
```
Close ends all subscriptions, waiting for them to finish, and discards any
further changes. It is safe to call more than once.


```go
func (p *Publisher) Remove(k Key)
```
Remove removes a single session.


```go
func (p *Publisher) ReportErrors(errs []SourceError)
```
ReportErrors replaces the errors held by p.


```go
func (p *Publisher) Sessions() ([]Session, []SourceError)
```
Sessions returns the sessions, sorted by SortSessions, and errors currently
held by p.


```go
func (p *Publisher) Subscribe(ctx context.Context, f Filter, capacity int) (Subscription, error)
```
Subscribe returns a Subscription to the sessions held by p that match f,
as described for Collector.Subscribe. capacity is the number of changes
buffered for the subscription, see patterns.PubSub; a subscription that
falls further behind is resynchronized, see Subscription.Dropped.


```go
func (p *Publisher) Sync(sessions []Session, errs []SourceError)
```
Sync replaces the sessions and errors held by p with sessions and errs,
publishing an event for every session that has been added, changed, ended
or removed, and an Errors event if errs differs from the errors previously
held.


```go
func (p *Publisher) Upsert(s Session)
```
Upsert adds or updates a single session.




### Type PublisherOption
```go
type PublisherOption func(*Publisher)
```
PublisherOption configures a Publisher.

### Functions

```go
func WithActivation(activate func(ctx context.Context) error, deactivate func()) PublisherOption
```
WithActivation configures a Publisher to call activate when it gains
its first subscription, and deactivate when it loses its last, so that a
collector need only discover sessions while there are subscribers. activate
is called before the new subscription is sent the existing sessions, so
that it can determine them, by calling Sync, first; if it returns an error,
so does Subscribe. The ctx passed to activate is that passed to Subscribe,
and is cancelled when that subscription ends, so activate should not use it
to govern work that continues until deactivate is called.




### Type Query
```go
type Query struct {
	Filter    EntryFilter
	Direction Direction
	// From is where to start reading, as returned in EntryPage.Next.
	From Position
	// Limit is the maximum number of entries to return; if not positive,
	// DefaultPageSize is used.
	Limit int
}
```
Query specifies a page of a session's contents.

### Methods

```go
func (q Query) PageSize() int
```
PageSize returns q.Limit, or DefaultPageSize if q.Limit is not positive.




### Type Session
```go
type Session interface {
	json.Marshaler
	// Agent returns the agent name, session ID, agent version, surface, and PID.
	Agent() (name, id, version string, surface Surface, pid int)
	// State returns the session state, whether it is currently running, and
	// its start and end times.
	State() (state string, running bool, started, ended time.Time)
	// Prompt returns the last prompt text, its working directory, and its
	// timestamp.
	Prompt() (text, dir string, at time.Time)
	// Contents returns the means of reading the session's contents. It is
	// never nil, but may be NoContents.
	Contents() Contents
}
```
Session describes a single AI coding agent session. The values it returns
must not change: a collector describes a change to a session by publishing a
new Session.

### Functions

```go
func FilterAndSort(sessions []Session, f Filter, now time.Time) []Session
```
FilterAndSort filters sessions according to f and sorts them newest first.




### Type Snapshot
```go
type Snapshot struct {
	GeneratedAt time.Time     `json:"generatedAt"`
	Sessions    []Session     `json:"sessions"`
	Errors      []SourceError `json:"errors,omitempty"`
}
```
Snapshot holds the collected sessions and any per-source errors from a scan.

### Functions

```go
func Collect(ctx context.Context, f Filter, cs ...Collector) (Snapshot, error)
```
Collect returns a Snapshot of the sessions of cs that match f, as of when
each has sent its existing sessions.




### Type SourceError
```go
type SourceError struct {
	Source string `json:"source"`
	Err    string `json:"error"`
}
```
SourceError records a non-fatal error encountered while scanning a source.


### Type Subscription
```go
type Subscription interface {
	// C returns the channel that events are sent on, which is closed when
	// the subscription ends.
	C() <-chan Event
	// Dropped returns the number of events that could not be delivered
	// because the subscriber did not keep up. A Subscription resynchronizes
	// a subscriber that falls behind by sending it Existing events, for
	// sessions that have been added or changed, and Removed events, for
	// those that have gone, followed by Synced, so that a subscriber that
	// maintains a set of sessions need not do anything; Dropped is for
	// information only.
	Dropped() uint64
	// Close ends the subscription. It is safe to call more than once.
	Close()
}
```
Subscription is a subscription to a collector's sessions.

### Functions

```go
func Merge(ctx context.Context, f Filter, cs ...Collector) (Subscription, error)
```
Merge subscribes to each of cs with f and returns a Subscription that
combines their events: it sends a single Synced event once every collector
has sent its first, and its Errors events carry the errors of all of the
collectors. A collector's subscription that ends before it has sent Synced
is treated as having done so. Its Dropped is the sum of theirs. It ends when
all of the collectors' subscriptions have ended, or when ctx is cancelled or
it is closed, which closes them.


```go
func NoSessions(ctx context.Context) Subscription
```
NoSessions returns a Subscription that sends only a Synced event and then
remains open, sending nothing more, until it is closed or ctx is cancelled.




### Type Surface
```go
type Surface string
```
Surface identifies the UI or execution environment of a session.


### Type Tracker
```go
type Tracker struct {
	// contains filtered or unexported fields
}
```
Tracker maintains the set of sessions, and errors, described by the events
sent to a Subscription. It is not safe for concurrent use.

### Functions

```go
func NewTracker() *Tracker
```
NewTracker returns a new, empty Tracker.



### Methods

```go
func (t *Tracker) Apply(ev Event)
```
Apply updates t with ev.


```go
func (t *Tracker) Len() int
```
Len returns the number of sessions held by t.


```go
func (t *Tracker) Snapshot(now time.Time) Snapshot
```
Snapshot returns the sessions held by t, sorted by SortSessions, and its
errors.


```go
func (t *Tracker) Synced() bool
```
Synced reports whether a Synced event has been applied.







