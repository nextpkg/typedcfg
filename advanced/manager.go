package advanced

import (
	"context"
	"fmt"
	"reflect"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/go-viper/mapstructure/v2"
	"github.com/knadh/koanf/v2"
	"github.com/nextpkg/typedcfg"
	"github.com/nextpkg/typedcfg/defaults"
	"github.com/nextpkg/typedcfg/validator"
)

var ErrClosed = typedcfg.ErrClosed

// ConfigManager publishes validated snapshots. Get is safe concurrently with
// Reload and Close when callers treat Get results as read-only.
type ConfigManager[T any] struct {
	sources      []source
	tag          string
	strict       bool
	expandEnv    bool
	validators   []func(*T) error
	onChange     []func(old, current *T)
	cfg          atomic.Pointer[T]
	mu           sync.Mutex
	closed       bool
	ctx          context.Context
	cancel       context.CancelFunc
	watcher      *fsnotify.Watcher
	changes      chan error
	stops        []func() error
	pollInterval time.Duration
	pollRemote   bool
	files        map[string]struct{}
	dataLinks    map[string]struct{}
	wg           sync.WaitGroup
	closeOnce    sync.Once
	errorsOnce   sync.Once
	closeErr     error
	errors       chan error
}

// Get returns the shared current snapshot without copying or allocating.
// Treat the entire object graph as read-only, including maps, slices and pointers.
// Use Snapshot when a mutable private copy is needed. Later reloads do not modify
// previously returned snapshots. A nil/uninitialized manager returns nil.
func (cm *ConfigManager[T]) Get() *T {
	if cm == nil {
		return nil
	}
	return cm.cfg.Load()
}

// Snapshot returns an independent deep copy of the current configuration.
// Mutating it does not affect the manager or other readers. Sharing the same
// copy between goroutines still requires synchronization for writes.
func (cm *ConfigManager[T]) Snapshot() *T {
	if cm == nil {
		return nil
	}
	snapshot, err := snapshotCopy(cm.cfg.Load())
	if err != nil {
		panic("typedcfg: invalid internal snapshot: " + err.Error())
	}
	return snapshot
}

// Reload re-reads all sources into a fresh configuration. Failures leave the
// previous snapshot intact. Reloads are serialized, including automatic reloads.
func (cm *ConfigManager[T]) Reload() error {
	if cm == nil {
		return ErrClosed
	}
	cm.mu.Lock()
	defer cm.mu.Unlock()
	if cm.closed || cm.ctx == nil {
		return ErrClosed
	}
	if err := cm.ctx.Err(); err != nil {
		return err
	}
	k := koanf.New(".")
	for _, src := range cm.sources {
		provider := src.provider
		if src.bindContext != nil {
			provider = src.bindContext(cm.ctx)
		}
		if err := k.Load(provider, src.parser); err != nil {
			name := src.path
			if name == "" {
				name = fmt.Sprintf("%T", src.provider)
			}
			return NewParseError(name, "failed to load source", err)
		}
	}
	var cfg T
	var pending []pendingDefault
	var err error
	if cm.expandEnv {
		pending, err = applyDefaultsWithEnv(&cfg)
	} else {
		err = defaults.SetDefaults(&cfg)
	}
	if err != nil {
		return NewParseError("defaults", "invalid default", err)
	}
	unmarshalConf := koanf.UnmarshalConf{Tag: cm.tag}
	if cm.strict {
		unmarshalConf.DecoderConfig = &mapstructure.DecoderConfig{
			ErrorUnused:      true,
			WeaklyTypedInput: true,
			DecodeHook: mapstructure.ComposeDecodeHookFunc(
				mapstructure.StringToTimeDurationHookFunc(),
				mapstructure.TextUnmarshallerHookFunc(),
			),
		}
	}
	if err := k.UnmarshalWithConf("", &cfg, unmarshalConf); err != nil {
		return NewParseError("decode", "failed to decode configuration", err)
	}
	for _, p := range pending {
		if p.field.IsZero() {
			return NewParseError("defaults", "invalid default", p.err)
		}
	}
	if cm.expandEnv {
		if err := expandStringsInPlace(reflect.ValueOf(&cfg)); err != nil {
			return NewParseError("environment", "invalid configuration", err)
		}
	}
	for _, fn := range cm.validators {
		if err := fn(&cfg); err != nil {
			return NewValidationError("validator", "invalid configuration", err)
		}
	}
	if err := validator.Validate(&cfg); err != nil {
		return NewValidationError("validator", "invalid configuration", err)
	}
	if err := cm.ctx.Err(); err != nil {
		return err
	}
	snapshot, err := snapshotCopy(&cfg)
	if err != nil {
		return NewParseError("snapshot", "configuration cannot be isolated", err)
	}
	if err := cm.ctx.Err(); err != nil {
		return err
	}
	prev := cm.cfg.Load()
	cm.cfg.Store(snapshot)
	if prev != nil && len(cm.onChange) > 0 && !reflect.DeepEqual(prev, snapshot) {
		for _, fn := range cm.onChange {
			fn(prev, snapshot)
		}
	}
	return nil
}

// Errors reports asynchronous watch/reload failures without logging globally.
// One pending error is buffered; additional errors may be dropped until consumed.
// The channel closes when watching stops or Close returns.
func (cm *ConfigManager[T]) Errors() <-chan error { return cm.errors }

func (cm *ConfigManager[T]) report(err error) {
	select {
	case cm.errors <- err:
	default:
	}
}

func (cm *ConfigManager[T]) closeErrors() { cm.errorsOnce.Do(func() { close(cm.errors) }) }

// Close stops and joins the watcher and prevents subsequent Reload calls.
// It also cancels in-flight AddURL requests.
// Concurrent/repeated calls are safe. Custom provider reads already in progress
// must finish before Close returns; providers own their I/O timeouts/resources.
func (cm *ConfigManager[T]) Close() error {
	if cm == nil {
		return nil
	}
	cm.closeOnce.Do(func() {
		if cm.cancel != nil {
			cm.cancel()
		}
		cm.mu.Lock()
		cm.closed = true
		cm.mu.Unlock()
		cm.wg.Wait()
		if cm.errors != nil {
			cm.closeErrors()
		}
	})
	return cm.closeErr
}
