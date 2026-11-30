# typedcfg

Typed configuration snapshots for Go 1.27.4+: JSON, defaults, custom validation,
atomic reads and optional polling, with no third-party runtime dependencies in
the core package (and without linking `net/http` or `crypto/tls` into local-only binaries).

## Load a JSON file

Save `{"port": 9000}` as `config.json`. The program prints `9000`. With `{}`
it prints the default, `8080`.

```go
package main

import (
    "fmt"

    "github.com/nextpkg/typedcfg"
)

type Config struct {
    Port int `json:"port" default:"8080"`
}

func (c *Config) Validate() error {
    if c.Port < 1 || c.Port > 65535 {
        return fmt.Errorf("port must be 1..65535")
    }
    return nil
}

func main() {
    cm := typedcfg.MustLoad[Config]("config.json")
    defer cm.Close()
    fmt.Println(cm.Get().Port)
}
```

Use `Load` to handle startup errors or `MustLoad` to panic on failure.
An empty path loads defaults only (without invoking the codec decoder). To
create a missing file from the defaults, pass `WithCreateIfMissing()`. Existing
files are preserved; atomic file creation requires hard-link support on the
target filesystem.

## Loader options

| Core option | Use |
| --- | --- |
| `WithCreateIfMissing()` | Create a missing local file from defaults (requires filesystem hard-link support). |
| `WithStrictJSON()` | Reject duplicate object keys, unknown struct fields, and trailing tokens (via Go 1.27 `encoding/json/v2`). |
| `WithCodec(decode, encode)` | Supply a decoder and an optional encoder for file creation. |
| `WithEnvExpansion(enabled)` | Expand `${NAME}` and `${NAME:-default}` (`$${NAME}` for literal `${NAME}`) in string values and scalar default tags. Off by default. |
| `WithValidation(fn)` | Append a validation function run before the config’s `Validate()` method (repeatable). |
| `WithOnChange(fn)` | Run a synchronous callback with read-only `(old, current)` snapshots after a reload publishes a changed configuration. |
| `WithWatch()` | Enable periodic reloads (unchanged poll ticks are skipped when env expansion is off). |
| `WithPollInterval(d)` | Set the interval for enabled polling. |
| `WithSubscription(subscribe)` | Reload on notifications with polling as a fallback. |

The [advanced builder](advanced/README.md) also supports `AddFS`, `WithTag`, `WithStrict`, `WithEnvExpansion`, `WithValidation`, `WithOnChange`, `WithWatch`, `WithPollInterval` and `WithCreateIfMissing`.

## Reload and read snapshots

After changing the port in the file to `9100`, reload the same manager:

```go
if err := cm.Reload(); err != nil {
    return err
}
fmt.Println(cm.Get().Port) // 9100
draft := cm.Snapshot()
draft.Port = 3000          // private copy
fmt.Println(cm.Get().Port) // still 9100
```

Each reload applies defaults, decodes and validates a fresh configuration.
Readers see the new version only after success. Treat everything reachable
from `Get()` as read-only and call it again to read the latest version.
Keep configuration structs plain data, with locks and runtime caches elsewhere.

For automatic updates, pass `WithWatch()` at load time. The default poll
interval is one second for files (and 30 seconds for `httpcfg.Load`). Change it with
`WithPollInterval`, consume watch errors from `cm.Errors()`, and react to
effective snapshot changes with `WithOnChange`:

```go
cm := typedcfg.MustLoad[Config]("config.json",
    typedcfg.WithWatch(),
    typedcfg.WithOnChange(func(old, current *Config) {
        fmt.Printf("port changed: %d -> %d\n", old.Port, current.Port)
    }),
)
```

Close the manager on shutdown. See the [watch](example/watch) and
[environment expansion](example/env-demo) examples.

## Benchmarks

On an Apple M4 with Go 1.27.4, `Get()` allocated **0 B/op**. Reloading
256 string key/value pairs from JSON took **224 allocations/op** (about
56 KiB/op), including decoding and publishing the snapshot.

```sh
go test -run '^$' -bench 'GetCostSmall|MapReload/plain' -benchmem
```

## Defaults and validation

Missing fields retain their defaults. Explicit JSON values, including zero
and false, override them. The core uses Go's `encoding/json` rules. For
`time.Duration`, supply numeric nanoseconds or use a custom codec.
See the [supported default tags](defaults/README.md).

Pass `WithStrictJSON()` to reject duplicate keys, unknown struct fields, and
trailing tokens via Go 1.27's `encoding/json/v2`.
The loader calls the struct's `Validate() error` method, as in the example
above. Use `WithValidation` for a separate validation function or the
optional validator module for validation tags.

## Environment expansion

Save this as `config.json` and run the application with `export APP_NAME=orders`.

```json
{"logDir": "/srv/${APP_NAME}/logs"}
```

```go
type Config struct {
    LogDir string `json:"logDir"`
}

cm := typedcfg.MustLoad[Config]("config.json", typedcfg.WithEnvExpansion(true))
defer cm.Close()
fmt.Println(cm.Get().LogDir) // /srv/orders/logs

literal := typedcfg.MustLoad[Config]("config.json") // expansion is off by default
defer literal.Close()
fmt.Println(literal.Get().LogDir) // /srv/${APP_NAME}/logs
```

If `APP_NAME` becomes empty or unset, `cm.Reload()` returns an error and
`cm.Get().LogDir` still holds `/srv/orders/logs`. Use `${APP_NAME:-default}` to
supply a fallback when a variable is unset or empty, or `$${APP_NAME}` to emit
a literal `${APP_NAME}`. A malformed placeholder such as `${}` fails the load.

The same option works with YAML and TOML codecs. Expansion runs once before
validation, including on defaults, embedded structs, and nested string values.
Map keys stay literal. Enable it for trusted configuration sources because the
file selects which process environment variables to read.

Numeric and boolean default tags expand before parsing. For example, a
`time.Duration` field with `default:"${TIMEOUT:-2s}"` gets two seconds when
`TIMEOUT` is unset, or `TIMEOUT`'s value when set. An explicit non-zero value
(or any explicit value on a pointer field) decoded from the configuration takes
precedence even if the placeholder variable is unset. Use literal numeric and
boolean tags for default-file creation.

## Optional modules

Install only capabilities used by the application.

| Capability | Import / API |
| --- | --- |
| HTTP(S) (stdlib-only subpackage) | `github.com/nextpkg/typedcfg/httpcfg` — `httpcfg.Load[T]` / `httpcfg.Source` |
| YAML | `github.com/nextpkg/typedcfg/adapters/yaml` — `yaml.Option()` / `yaml.StrictOption()`, yaml.v3 rules and yaml tags |
| File events | `github.com/nextpkg/typedcfg/adapters/filewatch` — `filewatch.Option(path)`, fsnotify |
| Validation tags | `github.com/nextpkg/typedcfg/validator` — `validator.Option()`, go-playground tags |
| Multiple sources, environment | [advanced](advanced/README.md) — `advanced.NewBuilder[T]()` |
| CLI flags (`urfave/cli/v3`) | `github.com/nextpkg/typedcfg/advanced/adapters/cliv3` — `cliv3.Provider(cmd, names...)` |

```go
cm := typedcfg.MustLoad[Config]("config.yaml",
    yaml.Option(), filewatch.Option("config.yaml"))
```

Use the same file path for the loader and watcher. For YAML, choose
`yaml.StrictOption()` to reject unknown struct fields and extra documents.
For layered files, environment overrides or CLI flags, see the
[advanced builder examples](advanced/README.md).

## Other configuration sources

| Source | How to load it |
| --- | --- |
| HTTP(S) | Use the stdlib-only `github.com/nextpkg/typedcfg/httpcfg` subpackage: call `httpcfg.Load[Config](ctx, url, httpcfg.Options{}, opts...)` or pass `httpcfg.Source(url, opts...)` to `LoadSource[Config]`. Select a YAML codec explicitly for YAML responses. |
| Embedded or directory filesystem | Call `LoadFS[Config](ctx, fsys, "config/app.json")` with an `embed.FS` or `os.DirFS`. The path is relative to the filesystem root. |
| Custom source | Pass a `func(context.Context) ([]byte, error)` to `LoadSource[Config]`. Use `WithCodec` for a custom format. |

`httpcfg` loads accept 2xx responses, honor `ETag`/`If-None-Match` and
`Last-Modified`/`If-Modified-Since` (`304 Not Modified`), and allow same-origin
redirects. The default timeout is 10 seconds and the body limit is 1 MiB. Use
`httpcfg.Options` to configure these limits, request headers or the client. Keeping
HTTP in `httpcfg` avoids pulling `net/http` and `crypto/tls` into local-only binaries.

Snapshot isolation supports plain Go data, `time.Time`, and `net/netip` value
types (`Addr`, `AddrPort`, `Prefix`). File watching via `adapters/filewatch`
handles atomic renames and Kubernetes ConfigMap `..data` symlink swaps.

Each reload reads the source again. Use `LoadContext` (or `httpcfg.Load`) to bind
a manager to a context. Custom sources should honor cancellation or bound I/O.
