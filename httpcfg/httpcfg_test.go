package httpcfg_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nextpkg/typedcfg"
	"github.com/nextpkg/typedcfg/httpcfg"
	"github.com/stretchr/testify/require"
)

type liveConfig struct {
	Port int    `json:"port" default:"8080"`
	Name string `json:"name" default:"service"`
}

func (c *liveConfig) Validate() error {
	if c.Port < 1 {
		return errors.New("port must be positive")
	}
	return nil
}

func TestHTTPPollingAndCancellation(t *testing.T) {
	var body atomic.Value
	body.Store(`{"port":9000}`)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		_, _ = fmt.Fprint(w, body.Load().(string))
	}))
	defer server.Close()

	cm, err := httpcfg.Load[liveConfig](
		t.Context(),
		server.URL,
		httpcfg.Options{Headers: http.Header{"Authorization": []string{"Bearer test"}}},
		typedcfg.WithWatch(),
		typedcfg.WithPollInterval(10*time.Millisecond),
	)
	require.NoError(t, err)
	defer func() {
		if err := cm.Close(); err != nil {
			t.Error(err)
		}
	}()

	body.Store(`{"port":9001}`)
	require.Eventually(t, func() bool { return cm.Get().Port == 9001 }, time.Second, time.Millisecond)

	body.Store(`{"port":-1}`)
	require.Eventually(t, func() bool {
		select {
		case err := <-cm.Errors():
			require.Error(t, err)
			return true
		default:
			return false
		}
	}, time.Second, time.Millisecond)
	require.Equal(t, 9001, cm.Get().Port)

	ctx, cancel := context.WithCancel(t.Context())
	ready := make(chan struct{})
	blocked := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { close(ready); <-r.Context().Done() }))
	defer blocked.Close()
	done := make(chan error, 1)
	go func() {
		_, err := httpcfg.Load[liveConfig](ctx, blocked.URL, httpcfg.Options{})
		done <- err
	}()
	<-ready
	cancel()
	select {
	case err := <-done:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(time.Second):
		t.Fatal("HTTP did not cancel")
	}
}

func TestUppercaseHTTPURLSchemeAndSource(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprint(w, `{"port":9123}`)
	}))
	defer server.Close()

	upper := "HTTP://" + strings.TrimPrefix(server.URL, "http://")
	src, err := httpcfg.Source(upper)
	require.NoError(t, err)
	cm, err := typedcfg.LoadSource[liveConfig](t.Context(), src)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, cm.Close()) })
	require.Equal(t, 9123, cm.Get().Port)

	_, err = httpcfg.Source(server.URL, httpcfg.Options{}, httpcfg.Options{})
	require.ErrorContains(t, err, "at most one")
	_, err = httpcfg.Source("file:///etc/passwd")
	require.Error(t, err)
}

func TestHTTPConditionalGetNotModified(t *testing.T) {
	var body atomic.Value
	body.Store(`{"port":9000}`)
	var etag atomic.Value
	etag.Store(`"v1"`)
	var notModifiedCount atomic.Int32
	var okCount atomic.Int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		curTag := etag.Load().(string)
		if r.Header.Get("If-None-Match") == curTag {
			notModifiedCount.Add(1)
			w.WriteHeader(http.StatusNotModified)
			return
		}
		okCount.Add(1)
		w.Header().Set("ETag", curTag)
		_, _ = fmt.Fprint(w, body.Load().(string))
	}))
	defer server.Close()

	cm, err := httpcfg.Load[liveConfig](t.Context(), server.URL, httpcfg.Options{})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, cm.Close()) })
	require.Equal(t, 9000, cm.Get().Port)
	require.EqualValues(t, 1, okCount.Load())

	// Reload while ETag matches receives 304 and preserves value.
	require.NoError(t, cm.Reload())
	require.Equal(t, 9000, cm.Get().Port)
	require.EqualValues(t, 1, notModifiedCount.Load())
	require.EqualValues(t, 1, okCount.Load())

	// Update ETag and payload: next Reload gets 200 and updates snapshot.
	etag.Store(`"v2"`)
	body.Store(`{"port":9001}`)
	require.NoError(t, cm.Reload())
	require.Equal(t, 9001, cm.Get().Port)
	require.EqualValues(t, 2, okCount.Load())
}
