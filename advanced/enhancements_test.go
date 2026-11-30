package advanced

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
	"time"

	"github.com/stretchr/testify/require"
)

func TestAddEnvOverridesCamelCaseJSONTagsDeterministically(t *testing.T) {
	type camelConfig struct {
		LogDir   string `json:"logDir"`
		Database struct {
			MaxConns int `json:"maxConns"`
		} `json:"database"`
		Labels map[string]string `json:"extraLabels"`
	}
	file := filepath.Join(t.TempDir(), "config.json")
	writeConfig(t, file, `{"logDir":"/from/file","database":{"maxConns":10},"extraLabels":{"env":"dev"}}`)
	t.Setenv("CAMEL_LOGDIR", "/from/env")
	t.Setenv("CAMEL_DATABASE__MAXCONNS", "42")
	t.Setenv("CAMEL_EXTRALABELS__ENV", "prod")

	for range 30 {
		cm, err := NewBuilder[camelConfig]().AddFile(file).AddEnv("CAMEL_").Build(t.Context())
		require.NoError(t, err)
		require.Equal(t, "/from/env", cm.Get().LogDir)
		require.Equal(t, 42, cm.Get().Database.MaxConns)
		require.Equal(t, "prod", cm.Get().Labels["env"])
		require.NoError(t, cm.Close())
	}
}

func TestAddEnvHonorsWithTagRegardlessOfOrder(t *testing.T) {
	type yamlTagged struct {
		LogDir string `yaml:"logDir"`
	}
	file := filepath.Join(t.TempDir(), "config.yaml")
	writeConfig(t, file, "logDir: /from/file\n")
	t.Setenv("ORD_LOGDIR", "/from/env")

	cm, err := NewBuilder[yamlTagged]().AddFile(file).AddEnv("ORD_").WithTag("yaml").Build(t.Context())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, cm.Close()) })
	require.Equal(t, "/from/env", cm.Get().LogDir)
}

func TestCreateIfMissingPreservesTimeAsText(t *testing.T) {
	type timeConfig struct {
		Port      int       `json:"port" default:"8080"`
		CreatedAt time.Time `json:"created_at"`
	}
	path := filepath.Join(t.TempDir(), "time.json")
	cm, err := NewBuilder[timeConfig]().AddFile(path).WithCreateIfMissing().Build(t.Context())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, cm.Close()) })

	data, err := os.ReadFile(path)
	require.NoError(t, err)
	var decoded timeConfig
	require.NoError(t, json.Unmarshal(data, &decoded))
	require.Equal(t, 8080, decoded.Port)
	require.True(t, decoded.CreatedAt.IsZero())
}

func TestAddFSAndPriority(t *testing.T) {
	fsys := fstest.MapFS{
		"base.yaml": &fstest.MapFile{Data: []byte("port: 8000\nmax_conns: 20\n")},
		"over.json": &fstest.MapFile{Data: []byte(`{"port":9090}`)},
	}
	cm, err := NewBuilder[testConfig]().
		AddFS(fsys, "base.yaml").
		AddFS(fsys, "over.json").
		Build(t.Context())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, cm.Close()) })
	require.Equal(t, 9090, cm.Get().Port)
	require.Equal(t, 20, cm.Get().MaxConns)

	_, err = NewBuilder[testConfig]().AddFS(nil, "base.yaml").Build(t.Context())
	require.Error(t, err)
	_, err = NewBuilder[testConfig]().AddFS(fsys, "../escape.yaml").Build(t.Context())
	require.Error(t, err)
	_, err = NewBuilder[testConfig]().AddFS(fsys, "config.toml").Build(t.Context())
	require.ErrorContains(t, err, "unsupported")
}

func TestWithStrictRejectsUnknownFields(t *testing.T) {
	type strictConfig struct {
		Port    int           `json:"port" default:"8080"`
		Timeout time.Duration `json:"timeout" default:"5s"`
	}
	good := filepath.Join(t.TempDir(), "good.yaml")
	writeConfig(t, good, "port: 9000\ntimeout: 2s\n")
	cm, err := NewBuilder[strictConfig]().AddFile(good).WithStrict().Build(t.Context())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, cm.Close()) })
	require.Equal(t, 9000, cm.Get().Port)
	require.Equal(t, 2*time.Second, cm.Get().Timeout)

	bad := filepath.Join(t.TempDir(), "bad.yaml")
	writeConfig(t, bad, "port: 9000\ntypo: true\n")
	_, err = NewBuilder[strictConfig]().AddFile(bad).WithStrict().Build(t.Context())
	require.Error(t, err)
}

func TestAdvancedEnvExpansionValidationAndOnChange(t *testing.T) {
	type appConfig struct {
		Port    int           `json:"port" default:"${ADV_PORT:-8080}" validate:"min=1,max=65535"`
		Timeout time.Duration `json:"timeout" default:"${ADV_TIMEOUT}"`
		DSN     string        `json:"dsn"`
		Literal string        `json:"literal"`
	}
	t.Setenv("ADV_DB", "postgres://db")
	file := filepath.Join(t.TempDir(), "app.json")
	writeConfig(t, file, `{"timeout":"3s","dsn":"${ADV_DB}/app","literal":"$${KEEP}"}`)

	var changes []string
	var validatorCalls int
	cm, err := NewBuilder[appConfig]().
		AddFile(file).
		WithEnvExpansion(true).
		WithValidation(func(c *appConfig) error {
			validatorCalls++
			if c.Port == 9999 {
				return errors.New("reserved port")
			}
			return nil
		}).
		WithOnChange(func(old, current *appConfig) {
			changes = append(changes, fmt.Sprintf("%d->%d", old.Port, current.Port))
		}).
		Build(t.Context())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, cm.Close()) })
	require.Equal(t, 8080, cm.Get().Port)
	require.Equal(t, 3*time.Second, cm.Get().Timeout)
	require.Equal(t, "postgres://db/app", cm.Get().DSN)
	require.Equal(t, "${KEEP}", cm.Get().Literal)
	require.Equal(t, 1, validatorCalls)
	require.Empty(t, changes)

	// Reload without effective change must not fire OnChange.
	require.NoError(t, cm.Reload())
	require.Empty(t, changes)

	// Failed validation preserves snapshot and does not fire OnChange.
	writeConfig(t, file, `{"port":9999,"timeout":"3s","dsn":"${ADV_DB}/app"}`)
	require.ErrorContains(t, cm.Reload(), "reserved port")
	require.Equal(t, 8080, cm.Get().Port)
	require.Empty(t, changes)

	// Valid change fires OnChange once.
	writeConfig(t, file, `{"port":9090,"timeout":"3s","dsn":"${ADV_DB}/app"}`)
	require.NoError(t, cm.Reload())
	require.Equal(t, 9090, cm.Get().Port)
	require.Equal(t, []string{"8080->9090"}, changes)

	// Nil callbacks rejected.
	_, err = NewBuilder[appConfig]().WithValidation(nil).Build(t.Context())
	require.Error(t, err)
	_, err = NewBuilder[appConfig]().WithOnChange(nil).Build(t.Context())
	require.Error(t, err)
}

func TestWatchKubernetesDataSymlinkSwap(t *testing.T) {
	dir := t.TempDir()
	v1 := filepath.Join(dir, "..2026_11_30_01")
	require.NoError(t, os.Mkdir(v1, 0700))
	writeConfig(t, filepath.Join(v1, "config.json"), `{"port":9001}`)
	dataLink := filepath.Join(dir, "..data")
	require.NoError(t, os.Symlink("..2026_11_30_01", dataLink))
	cfgLink := filepath.Join(dir, "config.json")
	require.NoError(t, os.Symlink(filepath.Join("..data", "config.json"), cfgLink))

	cm, err := NewBuilder[testConfig]().AddFile(cfgLink).WithWatch().Build(t.Context())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, cm.Close()) })
	require.Equal(t, 9001, cm.Get().Port)

	v2 := filepath.Join(dir, "..2026_11_30_02")
	require.NoError(t, os.Mkdir(v2, 0700))
	writeConfig(t, filepath.Join(v2, "config.json"), `{"port":9002}`)
	tmpLink := filepath.Join(dir, "..data_tmp")
	require.NoError(t, os.Symlink("..2026_11_30_02", tmpLink))
	require.NoError(t, os.Rename(tmpLink, dataLink))

	require.Eventually(t, func() bool { return cm.Get().Port == 9002 }, 3*time.Second, 10*time.Millisecond)
}
