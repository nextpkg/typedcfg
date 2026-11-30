package typedcfg

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestNetipSnapshotSupport(t *testing.T) {
	type netConfig struct {
		Addr   netip.Addr     `json:"addr"`
		Listen netip.AddrPort `json:"listen"`
		Allow  netip.Prefix   `json:"allow"`
		Peers  []netip.Addr   `json:"peers"`
	}
	raw := `{"addr":"127.0.0.1","listen":"127.0.0.1:8080","allow":"10.0.0.0/8","peers":["192.0.2.1"]}`
	cm, err := LoadSource[netConfig](t.Context(), func(context.Context) ([]byte, error) {
		return []byte(raw), nil
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, cm.Close()) })
	require.Equal(t, netip.MustParseAddr("127.0.0.1"), cm.Get().Addr)
	require.Equal(t, netip.MustParseAddrPort("127.0.0.1:8080"), cm.Get().Listen)
	require.Equal(t, netip.MustParsePrefix("10.0.0.0/8"), cm.Get().Allow)
	draft := cm.Snapshot()
	draft.Peers[0] = netip.MustParseAddr("192.0.2.2")
	require.Equal(t, netip.MustParseAddr("192.0.2.1"), cm.Get().Peers[0])
}

func TestMultipleWithValidationOptionsCompose(t *testing.T) {
	var order []string
	type cfg struct {
		Port int `json:"port" default:"8080"`
	}
	cm, err := Load[cfg]("",
		WithValidation(func(any) error { order = append(order, "first"); return nil }),
		WithValidation(func(any) error { order = append(order, "second"); return nil }),
	)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, cm.Close()) })
	require.Equal(t, []string{"first", "second"}, order)

	order = nil
	_, err = Load[cfg]("",
		WithValidation(func(any) error { order = append(order, "first"); return errors.New("stop early") }),
		WithValidation(func(any) error { order = append(order, "second"); return nil }),
	)
	require.ErrorContains(t, err, "stop early")
	require.Equal(t, []string{"first"}, order)
}

func TestConfigErrorNilSafety(t *testing.T) {
	var nilCE *ConfigError
	ce := NewParseError("src", "msg", nil)
	require.False(t, errors.Is(ce, nilCE))
	require.Equal(t, "", nilCE.Error())
	require.Nil(t, nilCE.Unwrap())
	require.True(t, nilCE.Is(nil))
	require.False(t, nilCE.Is(ce))
}

func TestScalarEnvDefaultDeferredWhenExplicitlyDecoded(t *testing.T) {
	type cfg struct {
		Port    int  `json:"port" default:"${UNSET_SCALAR_PORT}"`
		OptPort *int `json:"opt_port" default:"${UNSET_OPT_PORT}"`
	}
	cm, err := LoadSource[cfg](t.Context(), func(context.Context) ([]byte, error) {
		return []byte(`{"port":9000,"opt_port":0}`), nil
	}, WithEnvExpansion(true))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, cm.Close()) })
	require.Equal(t, 9000, cm.Get().Port)
	require.NotNil(t, cm.Get().OptPort)
	require.Equal(t, 0, *cm.Get().OptPort)

	// Missing explicit value still fails when env var is unset.
	_, err = LoadSource[cfg](t.Context(), func(context.Context) ([]byte, error) {
		return []byte(`{}`), nil
	}, WithEnvExpansion(true))
	require.ErrorContains(t, err, "UNSET_SCALAR_PORT")
}

func TestEnvExpansionFallbackAndEscaping(t *testing.T) {
	type cfg struct {
		Level   string   `json:"level" default:"${TC_LEVEL:-info}"`
		Port    int      `json:"port" default:"${TC_PORT:-8080}"`
		Empty   string   `json:"empty"`
		Literal string   `json:"literal"`
		KeepDD  string   `json:"keep_dd"`
		Mixed   []string `json:"mixed"`
	}
	t.Setenv("TC_SET", "prod")
	raw := `{"empty":"${TC_EMPTY:-}","literal":"$${NOT_A_VAR}","keep_dd":"a$$b","mixed":["$${KEEP}","${TC_SET:-dev}","${TC_MISSING:-fallback:val}"]}`
	cm, err := LoadSource[cfg](t.Context(), func(context.Context) ([]byte, error) {
		return []byte(raw), nil
	}, WithEnvExpansion(true))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, cm.Close()) })
	got := cm.Get()
	require.Equal(t, "info", got.Level)
	require.Equal(t, 8080, got.Port)
	require.Equal(t, "", got.Empty)
	require.Equal(t, "${NOT_A_VAR}", got.Literal)
	require.Equal(t, "a$$b", got.KeepDD)
	require.Equal(t, []string{"${KEEP}", "prod", "fallback:val"}, got.Mixed)
}

type embeddedBase struct {
	Host string   `json:"host" default:"${EMBED_HOST:-localhost}"`
	Port int      `json:"port" default:"8080"`
	Tags []string `json:"tags" default:"a,b"`
}

func TestEmbeddedUnexportedStructDefaultsExpansionAndSnapshot(t *testing.T) {
	type cfg struct {
		embeddedBase
	}
	t.Setenv("EMBED_HOST", "svc.internal")
	cm, err := Load[cfg]("", WithEnvExpansion(true))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, cm.Close()) })
	require.Equal(t, "svc.internal", cm.Get().Host)
	require.Equal(t, 8080, cm.Get().Port)
	require.Equal(t, []string{"a", "b"}, cm.Get().Tags)

	draft := cm.Snapshot()
	draft.Tags[0] = "mutated"
	require.Equal(t, "a", cm.Get().Tags[0])
}

func TestEmptyPathDefaultsOnlySkipsCustomCodec(t *testing.T) {
	type cfg struct {
		Port int `default:"8080"`
	}
	called := false
	cm, err := Load[cfg]("", WithCodec(func([]byte, any) error {
		called = true
		return errors.New("should not be called")
	}, nil))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, cm.Close()) })
	require.False(t, called)
	require.Equal(t, 8080, cm.Get().Port)
}

func TestUppercaseHTTPURLScheme(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprint(w, `{"port":9123}`)
	}))
	defer server.Close()
	upper := "HTTP://" + strings.TrimPrefix(server.URL, "http://")
	cm, err := Load[liveConfig](upper)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, cm.Close()) })
	require.Equal(t, 9123, cm.Get().Port)
}

func TestWithOnChangeAndPollingDeduplication(t *testing.T) {
	var raw atomic.Value
	raw.Store(`{"port":8080}`)
	var decodeCalls atomic.Int32
	var changes []string

	cm, err := LoadSource[liveConfig](
		t.Context(),
		func(context.Context) ([]byte, error) { return []byte(raw.Load().(string)), nil },
		WithCodec(func(data []byte, dst any) error {
			decodeCalls.Add(1)
			return decodeStrictJSON(data, dst)
		}, nil),
		WithWatch(),
		WithPollInterval(15*time.Millisecond),
		WithOnChange(func(old, current *liveConfig) {
			changes = append(changes, fmt.Sprintf("%d->%d", old.Port, current.Port))
		}),
	)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, cm.Close()) })
	require.Empty(t, changes)
	require.EqualValues(t, 1, decodeCalls.Load())

	// Wait through several poll intervals with unchanged bytes: decode must be skipped.
	time.Sleep(60 * time.Millisecond)
	require.EqualValues(t, 1, decodeCalls.Load())
	require.Empty(t, changes)

	// Invalid update must not trigger OnChange.
	raw.Store(`{"port":-1}`)
	select {
	case err := <-cm.Errors():
		require.Error(t, err)
	case <-time.After(time.Second):
		t.Fatal("expected watch error")
	}
	require.Empty(t, changes)

	// Valid update triggers OnChange once with old and new snapshots.
	raw.Store(`{"port":9090}`)
	require.Eventually(t, func() bool { return cm.Get().Port == 9090 }, time.Second, 5*time.Millisecond)
	require.NoError(t, cm.Close())
	require.Equal(t, []string{"8080->9090"}, changes)

	// Wrong type or nil callback is rejected at Load time.
	type otherCfg struct{ Port int }
	_, err = Load[liveConfig]("", WithOnChange(func(_, _ *otherCfg) {}))
	require.ErrorContains(t, err, "onChange callback expects")
	_, err = Load[liveConfig]("", WithOnChange[liveConfig](nil))
	require.ErrorContains(t, err, "onChange callback is nil")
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

	cm, err := LoadContext[liveConfig](t.Context(), server.URL)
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
