# Package [cloudeng.io/ai/agents/internal/sessionimpl](https://pkg.go.dev/cloudeng.io/ai/agents/internal/sessionimpl?tab=doc)

```go
import cloudeng.io/ai/agents/internal/sessionimpl
```

Package sessionimpl provides helpers shared by the agentsessions collector
implementations.

## Functions
### Func MarshalSessionJSON
```go
func MarshalSessionJSON(s agentsessions.Session) ([]byte, error)
```
MarshalSessionJSON encodes an agentsessions.Session into the standard JSON
representation shared by session collectors.




