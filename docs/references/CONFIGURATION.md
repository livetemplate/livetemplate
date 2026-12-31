# LiveTemplate Configuration Guide

LiveTemplate supports configuration via **environment variables** following the [12-factor app](https://12factor.net/config) methodology. All configuration variables use the `LVT_` prefix.

## Quick Start

### Basic Configuration

```bash
# Set connection limits
export LVT_MAX_CONNECTIONS=10000
export LVT_MAX_CONNECTIONS_PER_GROUP=100

# Configure allowed origins for WebSocket connections
export LVT_ALLOWED_ORIGINS="https://example.com,https://app.example.com"

# Set shutdown timeout
export LVT_SHUTDOWN_TIMEOUT=30s

# Set the log level your app applies (see LVT_LOG_LEVEL below)
export LVT_LOG_LEVEL=info
```

### Using in Code

`New` reads these variables itself, before the options you pass in code, so an option in code always wins. A variable that is not set changes nothing, and an invalid value makes `New` return an error:

```go
tmpl, err := livetemplate.New("app") // LVT_DEV_MODE, LVT_MAX_CONNECTIONS, ... apply
```

To read the configuration yourself, for example to log it or to validate it before you build anything, use `LoadEnvConfig`:

```go
package main

import (
    "log"
    "github.com/livetemplate/livetemplate"
)

func main() {
    // Load configuration from environment variables
    envConfig, err := livetemplate.LoadEnvConfig()
    if err != nil {
        log.Fatal("Failed to load config:", err)
    }

    // Validate configuration
    if err := envConfig.Validate(); err != nil {
        log.Fatal("Invalid config:", err)
    }

    // Create template with environment-based configuration
    tmpl := livetemplate.New("app", envConfig.ToOptions()...)

    // ... rest of your application
}
```

## Environment Variables

### Connection Limits

#### `LVT_MAX_CONNECTIONS`

Maximum number of concurrent WebSocket connections across all users.

- **Type**: Integer
- **Default**: `0` (unlimited)
- **Example**: `LVT_MAX_CONNECTIONS=10000`
- **Validation**: Must be >= 0

**Use case**: Prevent resource exhaustion and OOM kills by limiting total connections.

#### `LVT_MAX_CONNECTIONS_PER_GROUP`

Maximum number of connections per session group (user/session).

- **Type**: Integer
- **Default**: `0` (unlimited)
- **Example**: `LVT_MAX_CONNECTIONS_PER_GROUP=100`
- **Validation**: Must be >= 0

**Use case**: Prevent a single user from exhausting all connection slots (DoS protection).

### WebSocket Configuration

#### `LVT_ALLOWED_ORIGINS`

Comma-separated list of allowed WebSocket origins for CORS.

- **Type**: String (comma-separated URLs)
- **Default**: Empty (allow all in dev mode, restrict in production)
- **Example**: `LVT_ALLOWED_ORIGINS="https://example.com,https://app.example.com"`
- **Validation**: None

**Use case**: Security - prevent unauthorized domains from connecting to your WebSocket endpoint.

**Note**: Whitespace around commas is automatically trimmed.

#### `LVT_WEBSOCKET_DISABLED`

Disable WebSocket connections (HTTP-only mode).

- **Type**: Boolean
- **Default**: `false`
- **Example**: `LVT_WEBSOCKET_DISABLED=true`
- **Accepted values**: `true`, `false`, `1`, `0`, `yes`, `no`, `on`, `off` (case-insensitive)

**Use case**: Testing or deployments where WebSocket is not available.

#### `LVT_WS_BUFFER_SIZE`

WebSocket send buffer size per connection (async message queuing).

- **Type**: Integer
- **Default**: `50`
- **Example**: `LVT_WS_BUFFER_SIZE=100`
- **Validation**: Must be > 0 (invalid values log a warning and fall back to the default — no error is returned)

**Use case**: Tune WebSocket backpressure behavior. Larger buffers handle burst traffic; smaller buffers reduce memory per connection.

**Recommended values**:
- Low traffic / memory constrained: `10`-`25`
- Normal traffic: `50` (default)
- High traffic / burst heavy: `100`-`1000`

**Note**: This variable is loaded directly in `New()`, not via `LoadEnvConfig()`.

### Application Mode

#### `LVT_INSPECT`

Write one record to stderr for each update, without a change in the code of the app. A record says if the page in the browser is correct. It also has the bytes of each change, and the rule that sent it. If a stage of the server made the page wrong, the record names this stage, and its rule if there is one. If the server made no mistake, the text says that the fault is in the browser. A line of JSON then has the verdict `wrong` and no `fault`. If an earlier update of the page was wrong, the record has its number, in JSON as `earlier`.

- **Type**: String
- **Default**: empty, which writes nothing
- **Accepted values**: `log` (text for a person), `json` (one line of JSON for each update). With another value, `New()` returns an error.
- **Example**: `LVT_INSPECT=log go run .`

**Use case**: Find out why a page is wrong, or why an update is large. To see the records on a page, use the option `WithInspect`.

**CAUTION**: Do not use this variable in an app with real users. Each browser then sends its full page back after each update, and the updates are slower. The log has the keys of rows and the actions of the templates, and no other value of the app.

#### `LVT_DEV_MODE`

Enable development mode.

- **Type**: Boolean
- **Default**: `false`
- **Example**: `LVT_DEV_MODE=true`
- **Accepted values**: `true`, `false`, `1`, `0`, `yes`, `no`, `on`, `off` (case-insensitive)

**Features when enabled**:
- Allows **all** WebSocket origins — disables the same-origin/CSRF check, so `WithPermissiveOriginCheck()` is redundant in dev (**never enable in production**)
- Exposes `{{.lvt.DevMode}}` to templates

**Use case**: Local development and debugging.

### UI Behavior

#### `LVT_LOADING_DISABLED`

Disable the automatic loading indicator on page load.

- **Type**: Boolean
- **Default**: `false`
- **Example**: `LVT_LOADING_DISABLED=true`
- **Accepted values**: `true`, `false`, `1`, `0`, `yes`, `no`, `on`, `off` (case-insensitive)

**Use case**: Custom loading indicators or SSR scenarios.

#### `LVT_PROGRESSIVE_ENHANCEMENT`

Enable non-JS form submission support via POST-Redirect-GET pattern.

- **Type**: Boolean
- **Default**: `true`
- **Example**: `LVT_PROGRESSIVE_ENHANCEMENT=false`
- **Accepted values**: `true`, `false`, `1`, `0`, `yes`, `no`, `on`, `off` (case-insensitive)
- **Validation**: Invalid values cause a startup error via `LoadEnvConfig()`

**Use case**: When enabled, HTTP form submissions from non-JavaScript clients receive full HTML page responses. Disable if you only support WebSocket-capable clients.

#### `LVT_TEMPLATE_BASE_DIR`

Base directory for template auto-discovery.

- **Type**: String (file path)
- **Default**: Empty. `New` searches the directory of the Go file that calls it. If that has no templates or does not exist, `New` searches `./templates`, or the working directory if there is no `./templates`.
- **Example**: `LVT_TEMPLATE_BASE_DIR=./templates`

**Use case**: Name the directory yourself, for example when a container has the templates in another place.

#### `LVT_MAX_TEMPLATE_DEPTH`

Maximum nesting depth for recursive `{{template}}` invocations while building the reactive tree.

- **Type**: Integer
- **Default**: `128`
- **Example**: `LVT_MAX_TEMPLATE_DEPTH=256`
- **Validation**: Must be a positive integer; an invalid value is a hard startup error
- **Option**: `WithMaxTemplateDepth(n)`

**Use case**: Recursive templates (file trees, comment threads, nested navigation) render self-referential data. This cap stops a *cycle in the data* — a node whose children contain itself — from overflowing the stack, surfacing an error instead. Raise it only when your data is legitimately deeper than the default; the cap is a safety net, not a tuning knob. See [Template Support Matrix — Recursion depth](template-support-matrix.md#recursion-depth) for the first-render versus update behavior.

### Graceful Shutdown

#### `LVT_SHUTDOWN_TIMEOUT`

The longest a handler waits in `Shutdown` for its connections to close, before it force-closes them.

- **Type**: Duration
- **Default**: `0`, no cap
- **Example**: `LVT_SHUTDOWN_TIMEOUT=45s`
- **Format**: Go duration format (`30s`, `1m`, `500ms`, `1h30m`)
- **Validation**: Must not be negative. `0` removes the cap
- **Option**: `WithShutdownTimeout(d)`

`Shutdown` stops at whichever comes first: this timeout or the deadline on the context you pass. With `0`, only the context bounds the wait.

**Recommended values**:
- Development: `10s`
- Production: `30s` - `60s`
- Long-running operations: `2m` - `5m`

#### Close the pages at a restart

Call `livetemplate.Shutdown` before `Shutdown` of the `http.Server`, because the server does not wait for WebSockets:

```go
ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
defer cancel()
pagesCtx, pagesCancel := context.WithTimeout(ctx, 30*time.Second)
defer pagesCancel()
err := errors.Join(livetemplate.Shutdown(pagesCtx), server.Shutdown(ctx))
```

`livetemplate.Shutdown` closes the pages of all handlers of the program at the same time. It finds each handler that `Handle` made, also behind middleware, in a type of your app or in a library. Call `server.Shutdown` directly after it, and do other work after both. In the time between them, a handler that your app makes can open pages, and the restart cuts them.

The server has 5 seconds more than the pages. A form over HTTP can start until all pages are closed, so with one time for both, a restart could cut it.

In two cases, call the method `Shutdown` of your handlers:

- **Parallel tests, or two apps in one process.** The function closes the pages of all of them. Later WebSockets of these handlers get a 503, and the log says it one time for each handler.
- **A type of your app with its own method `Shutdown`.** The function does not call your method, so call it yourself.

The function waits until no action runs on these pages. `server.Shutdown` waits for the actions over HTTP. If the time is over before that, `errors.Is(err, context.DeadlineExceeded)` is true.

Do not wait for it in an action on a WebSocket, because it waits for this action. If a button of your app ends the program, send the signal to end from the action.

A restart also cancels the work of [`Async`](api-reference.md#async). Put work that must end, such as a payment, into the action itself or into a background job.

`Shutdown` refuses new WebSockets from the start, and closes all open pages at once.

With [`WithPubSubBroadcaster`](pubsub.md), the app has other servers, and each closed page connects to one of them and runs `Mount`. So `Shutdown` closes 100 pages or more in groups, over 5 seconds, or over half of the time limit if that is shorter. The function counts the pages of all handlers with a broadcaster together. A page works until its turn.

An app without a broadcaster has no groups, also if its new process starts before the old one ends (blue-green).

A browser has 5 seconds to answer the close message, or half of the time limit if that is shorter. Then `Shutdown` closes its connection. So `Shutdown` needs 5 seconds at most, or 10 seconds with groups. It needs longer only for an action that still runs.

### Logging

#### `LVT_LOG_LEVEL`

The log level for your app to apply. LiveTemplate does not apply it.

- **Type**: String
- **Default**: `info`
- **Example**: `LVT_LOG_LEVEL=debug`
- **Accepted values**: `debug`, `info`, `warn`, `error` (case-insensitive)
- **Validation**: Must be one of the accepted values

LiveTemplate logs through the default `log/slog` logger, which your app owns. So the variable takes effect only when you pass `envConfig.SlogLevel()` to the handler you install:

```go
slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{
    Level: envConfig.SlogLevel(),
})))
```

### Observability

#### `LVT_METRICS_ENABLED`

Turns metrics recording and the Prometheus export on or off.

- **Type**: Boolean
- **Default**: `true`
- **Example**: `LVT_METRICS_ENABLED=false`
- **Accepted values**: `true`, `false`, `1`, `0`, `yes`, `no`, `on`, `off` (case-insensitive)
- **Option**: `WithMetricsDisabled()`

When `false`, the handler records nothing and `handler.MetricsHandler()` answers `404 Not Found`.

## Configuration Examples

### Development Environment

```bash
export LVT_DEV_MODE=true
export LVT_LOG_LEVEL=debug
export LVT_SHUTDOWN_TIMEOUT=10s
```

### Production Environment

```bash
export LVT_MAX_CONNECTIONS=10000
export LVT_MAX_CONNECTIONS_PER_GROUP=100
export LVT_ALLOWED_ORIGINS="https://example.com,https://app.example.com"
export LVT_SHUTDOWN_TIMEOUT=30s
export LVT_LOG_LEVEL=info
export LVT_METRICS_ENABLED=true
export LVT_WS_BUFFER_SIZE=100
```

### High-Security Environment

```bash
export LVT_MAX_CONNECTIONS=5000
export LVT_MAX_CONNECTIONS_PER_GROUP=50
export LVT_ALLOWED_ORIGINS="https://secure.example.com"
export LVT_SHUTDOWN_TIMEOUT=45s
export LVT_LOG_LEVEL=warn
```

### Testing/CI Environment

```bash
export LVT_WEBSOCKET_DISABLED=true
export LVT_LOADING_DISABLED=true
export LVT_METRICS_ENABLED=false
export LVT_LOG_LEVEL=error
```

## Docker Compose Example

```yaml
version: '3.8'
services:
  app:
    image: myapp:latest
    environment:
      LVT_MAX_CONNECTIONS: "10000"
      LVT_MAX_CONNECTIONS_PER_GROUP: "100"
      LVT_ALLOWED_ORIGINS: "https://example.com"
      LVT_SHUTDOWN_TIMEOUT: "30s"
      LVT_LOG_LEVEL: "info"
      LVT_METRICS_ENABLED: "true"
      LVT_WS_BUFFER_SIZE: "100"
    ports:
      - "8080:8080"
```

## Kubernetes ConfigMap Example

```yaml
apiVersion: v1
kind: ConfigMap
metadata:
  name: livetemplate-config
data:
  LVT_MAX_CONNECTIONS: "10000"
  LVT_MAX_CONNECTIONS_PER_GROUP: "100"
  LVT_ALLOWED_ORIGINS: "https://example.com,https://app.example.com"
  LVT_SHUTDOWN_TIMEOUT: "30s"
  LVT_LOG_LEVEL: "info"
  LVT_METRICS_ENABLED: "true"
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: myapp
spec:
  template:
    spec:
      containers:
      - name: app
        image: myapp:latest
        envFrom:
        - configMapRef:
            name: livetemplate-config
```

## Programmatic Configuration

You can also configure LiveTemplate programmatically using options:

```go
tmpl := livetemplate.New("app",
    livetemplate.WithMaxConnections(10000),
    livetemplate.WithMaxConnectionsPerGroup(100),
    livetemplate.WithAllowedOrigins([]string{"https://example.com"}),
    livetemplate.WithDevMode(false),
)
```

### Additional Option Functions

| Option | Description |
|--------|-------------|
| `WithUpgrader(upgrader)` | Custom `*websocket.Upgrader` for WebSocket connections |
| `WithUpload(name, config)` | Configure file upload fields (see [Upload Reference](uploads.md)) |
| `WithPubSubBroadcaster(broadcaster)` | Redis pub/sub for distributed deployments |
| `WithComponentTemplates(sets...)` | Register component template sets |
| `WithIgnoreTemplateDirs(dirs...)` | Skip directories during template discovery |
| `WithPermissiveOriginCheck()` | Bypass origin check without dev mode (`WithDevMode` already relaxes origins) |
| `WithProgressiveEnhancement(enabled)` | Non-JS form submission support (default: true) |
| `WithCookieMaxAge(duration)` | Session cookie max age (default: 365 days) |

**Note**: Programmatic configuration takes precedence over environment variables.

## Validation

Configuration is automatically validated when loaded:

```go
envConfig, err := livetemplate.LoadEnvConfig()
if err != nil {
    // Handle invalid environment variable format
    log.Fatal(err)
}

// Explicit validation
if err := envConfig.Validate(); err != nil {
    // Handle invalid configuration values
    log.Fatal(err)
}
```

**Common validation errors**:
- Negative connection limits
- Invalid duration format
- Invalid log level
- Negative shutdown timeout

## Best Practices

1. **Use environment variables in production**: Never hardcode configuration in source code
2. **Set connection limits**: Always set `LVT_MAX_CONNECTIONS` to prevent OOM
3. **Configure allowed origins**: Set `LVT_ALLOWED_ORIGINS` in production for security
4. **Use appropriate shutdown timeout**: Balance between graceful shutdown and deployment speed
5. **Enable metrics in production**: Keep `LVT_METRICS_ENABLED=true` for observability
6. **Use ConfigMaps in Kubernetes**: Centralize configuration management
7. **Validate on startup**: Always call `Validate()` before running your application

## Troubleshooting

### "Invalid LVT_MAX_CONNECTIONS" error

**Cause**: Value is not a valid integer or is negative.

**Solution**: Use a non-negative integer: `LVT_MAX_CONNECTIONS=10000`

### "Invalid LVT_SHUTDOWN_TIMEOUT" error

**Cause**: Value is not in Go duration format.

**Solution**: Use Go duration format: `LVT_SHUTDOWN_TIMEOUT=30s`

### WebSocket connections failing

**Cause**: Origin not in `LVT_ALLOWED_ORIGINS`.

**Solution**: Add your domain to allowed origins or set `LVT_DEV_MODE=true` for development.

### Metrics endpoint returns 404

**Cause**: `LVT_METRICS_ENABLED=false`, or the template was built with `WithMetricsDisabled()`

**Solution**: Set `LVT_METRICS_ENABLED=true` (default)

## See Also

- [ROADMAP.md](../../ROADMAP.md) - Project roadmap
- [OBSERVABILITY.md](../guides/OBSERVABILITY.md) - Logging and metrics guide
- [SCALING.md](../guides/SCALING.md) - Scaling recommendations
