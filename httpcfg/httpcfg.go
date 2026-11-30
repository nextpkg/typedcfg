// Package httpcfg provides bounded HTTP(S) configuration sources for typedcfg.
// It uses only the Go standard library so callers who only load local files do
// not link net/http or crypto/tls into their binaries.
package httpcfg

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/nextpkg/typedcfg"
	"github.com/nextpkg/typedcfg/internal/httpconfig"
)

// Options controls bounded HTTP(S) reads. Zero values default to a 10-second
// timeout, a 1 MiB response body limit, and http.DefaultClient. Headers and the
// client are copied when the source is created.
type Options struct {
	Timeout  time.Duration
	MaxBytes int64
	Headers  http.Header
	Client   *http.Client
}

// Source returns a typedcfg.Source that fetches configuration from an absolute
// HTTP(S) URL. It accepts at most one Options value, enforces same-origin
// redirects, honors ETag/Last-Modified conditional GETs (304 Not Modified), and
// cancels in-flight requests with the passed context.
func Source(address string, opts ...Options) (typedcfg.Source, error) {
	if len(opts) > 1 {
		return nil, errors.New("httpcfg.Source accepts at most one Options value")
	}
	var o Options
	if len(opts) == 1 {
		o = opts[0]
	}
	reader, err := httpconfig.New(address, httpconfig.Options{
		Timeout:  o.Timeout,
		MaxBytes: o.MaxBytes,
		Headers:  o.Headers,
		Client:   o.Client,
	})
	if err != nil {
		return nil, err
	}
	return reader.Read, nil
}

// Load reads a configuration from an HTTP(S) URL into a typedcfg.ConfigManager.
// When typedcfg.WithWatch() is passed without an explicit poll interval, polling
// defaults to 30 seconds.
func Load[T any](ctx context.Context, address string, httpOpts Options, opts ...typedcfg.Option) (*typedcfg.ConfigManager[T], error) {
	src, err := Source(address, httpOpts)
	if err != nil {
		return nil, err
	}
	merged := make([]typedcfg.Option, 0, len(opts)+1)
	merged = append(merged, typedcfg.WithPollInterval(30*time.Second))
	merged = append(merged, opts...)
	return typedcfg.LoadSource[T](ctx, src, merged...)
}
