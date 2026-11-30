package advanced

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/knadh/koanf/parsers/json"
	"github.com/knadh/koanf/parsers/yaml"
	"github.com/knadh/koanf/providers/env"
	"github.com/knadh/koanf/providers/file"
	"github.com/knadh/koanf/v2"
)

type source struct {
	provider    koanf.Provider
	parser      koanf.Parser
	path        string
	envPrefix   string
	bindContext func(context.Context) koanf.Provider
	poll        bool
}

// Builder configures ordered sources. Later sources override earlier ones.
// Configure it before Build; concurrent mutation is not supported.
type Builder[T any] struct {
	sources         []source
	watch           bool
	strict          bool
	expandEnv       bool
	pollInterval    time.Duration
	createIfMissing bool
	tag             string
	validators      []func(*T) error
	onChange        []func(old, current *T)
	err             error
}

func NewBuilder[T any]() *Builder[T] { return &Builder[T]{tag: "json"} }

// AddFile adds a JSON or YAML file. Unsupported extensions fail at Build.
func (b *Builder[T]) AddFile(path string) *Builder[T] {
	var parser koanf.Parser
	switch strings.ToLower(filepath.Ext(path)) {
	case ".json":
		parser = json.Parser()
	case ".yml", ".yaml":
		parser = yaml.Parser()
	default:
		b.err = errors.Join(b.err, fmt.Errorf("unsupported configuration extension: %s", path))
		return b
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		b.err = errors.Join(b.err, err)
		return b
	}
	b.sources = append(b.sources, source{provider: file.Provider(abs), parser: parser, path: abs})
	return b
}

// AddEnv strips prefix, maps double underscores to dots, and aligns key casing
// with the target struct's decoding tags (including camelCase tags).
// APP_DATABASE__MAX_CONNS maps to database.max_conns; single underscores remain literal.
func (b *Builder[T]) AddEnv(prefix string) *Builder[T] {
	b.sources = append(b.sources, source{envPrefix: prefix})
	return b
}

// AddProvider pairs a provider with an explicit parser; nil uses provider.Read().
// WithWatch subscribes to providers implementing WatchProvider.
func (b *Builder[T]) AddProvider(provider koanf.Provider, parser koanf.Parser) *Builder[T] {
	if provider == nil || isNil(provider) {
		b.err = errors.Join(b.err, fmt.Errorf("configuration provider is nil"))
		return b
	}
	b.sources = append(b.sources, source{provider: provider, parser: parser})
	return b
}

func isNil(v any) bool {
	switch reflect.ValueOf(v).Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return reflect.ValueOf(v).IsNil()
	}
	return false
}

// WithTag selects one decoding tag for all sources (default: json).
// Use "koanf" for existing koanf-tagged structs, including squash tags.
func (b *Builder[T]) WithTag(tag string) *Builder[T] {
	if tag == "" {
		b.err = errors.Join(b.err, fmt.Errorf("decoding tag must not be empty"))
	} else {
		b.tag = tag
	}
	return b
}

// WithStrict rejects unknown configuration keys that do not match any field on T.
func (b *Builder[T]) WithStrict() *Builder[T] { b.strict = true; return b }

// WithEnvExpansion controls expansion of ${NAME} and ${NAME:-default} in decoded
// string values and in numeric and boolean default tags. Use $${NAME} for a literal.
func (b *Builder[T]) WithEnvExpansion(enabled bool) *Builder[T] { b.expandEnv = enabled; return b }

// WithValidation appends a custom validation callback run before tag and method
// validation. Multiple callbacks run in registration order.
func (b *Builder[T]) WithValidation(fn func(*T) error) *Builder[T] {
	if fn == nil {
		b.err = errors.Join(b.err, fmt.Errorf("validator is nil"))
	} else {
		b.validators = append(b.validators, fn)
	}
	return b
}

// WithOnChange registers a callback invoked after Reload publishes a changed
// snapshot. Callbacks run synchronously in registration order with read-only old
// and current snapshots and must not call Reload or Close on the same manager.
func (b *Builder[T]) WithOnChange(fn func(old, current *T)) *Builder[T] {
	if fn == nil {
		b.err = errors.Join(b.err, fmt.Errorf("onChange callback is nil"))
	} else {
		b.onChange = append(b.onChange, fn)
	}
	return b
}

// WithWatch watches AddFile sources, polls AddURL sources, and subscribes to
// WatchProvider sources. The Build context bounds watcher lifetime.
func (b *Builder[T]) WithWatch() *Builder[T] { b.watch = true; return b }

// WithPollInterval sets the remote refresh interval used with WithWatch (default
// 30 seconds). HTTP sources are polled; subscribed providers are re-read to
// recover from missed notifications. Each tick reloads all sources serially.
func (b *Builder[T]) WithPollInterval(interval time.Duration) *Builder[T] {
	if interval <= 0 {
		b.err = errors.Join(b.err, fmt.Errorf("poll interval must be positive"))
	} else {
		b.pollInterval = interval
	}
	return b
}

// WithCreateIfMissing initializes missing AddFile sources from default tags at
// Build time. Existing files are never overwritten. Environment/CLI values are
// not written to disk. Reload does not recreate files deleted after startup.
func (b *Builder[T]) WithCreateIfMissing() *Builder[T] {
	b.createIfMissing = true
	return b
}

func (b *Builder[T]) Build(ctx context.Context) (*ConfigManager[T], error) {
	if b.err != nil {
		return nil, b.err
	}
	if ctx == nil {
		return nil, fmt.Errorf("context is nil")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	targetType := reflect.TypeFor[T]()
	if targetType.Kind() != reflect.Struct {
		return nil, fmt.Errorf("configuration type must be a struct")
	}
	if b.createIfMissing {
		if err := b.createMissingFiles(ctx); err != nil {
			return nil, err
		}
	}
	keyIndex := buildTagKeyIndex(targetType, b.tag)
	sources := make([]source, len(b.sources))
	for i, src := range b.sources {
		if src.provider == nil && src.bindContext == nil {
			prefix := src.envPrefix
			src.provider = env.ProviderWithValue(prefix, ".", func(key, value string) (string, any) {
				raw := strings.ToLower(strings.ReplaceAll(strings.TrimPrefix(key, prefix), "__", "."))
				if raw == "" {
					return "", value
				}
				return keyIndex.resolve(raw), value
			})
		}
		sources[i] = src
	}
	ctx, cancel := context.WithCancel(ctx)
	cm := &ConfigManager[T]{
		sources:    sources,
		tag:        b.tag,
		strict:     b.strict,
		expandEnv:  b.expandEnv,
		validators: slices.Clone(b.validators),
		onChange:   slices.Clone(b.onChange),
		ctx:        ctx,
		cancel:     cancel,
		errors:     make(chan error, 1),
	}
	cm.pollInterval = b.pollInterval
	if cm.pollInterval == 0 {
		cm.pollInterval = 30 * time.Second
	}
	if b.watch {
		if err := cm.prepareWatch(); err != nil {
			cancel()
			return nil, errors.Join(err, cm.stopWatching())
		}
	}
	if err := cm.Reload(); err != nil {
		cancel()
		return nil, errors.Join(err, cm.stopWatching())
	}
	if b.watch {
		cm.wg.Add(1)
		go cm.watchSources()
	}
	return cm, nil
}

func (b *Builder[T]) MustBuild() *ConfigManager[T] {
	cm, err := b.Build(context.Background())
	if err != nil {
		panic(err)
	}
	return cm
}
