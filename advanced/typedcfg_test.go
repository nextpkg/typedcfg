package advanced

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type TypedConfig struct {
	Name    string `json:"name"`
	Port    int    `json:"port"`
	Enabled bool   `json:"enabled"`
}

func TestMustLoad(t *testing.T) {
	t.Run("successful load", func(t *testing.T) {
		// Create a temporary config file
		tmpDir := t.TempDir()
		configFile := filepath.Join(tmpDir, "config.json")
		configContent := `{"name":"must-load-test","port":8080,"enabled":true}`
		err := os.WriteFile(configFile, []byte(configContent), 0644)
		require.NoError(t, err)

		assert.NotPanics(t, func() {
			cm := MustLoad[TypedConfig](configFile)
			assert.NotNil(t, cm)

			// Verify config was loaded correctly
			config := cm.Get()
			assert.NotNil(t, config)
			assert.Equal(t, "must-load-test", config.Name)
			assert.Equal(t, 8080, config.Port)
			assert.True(t, config.Enabled)

			// Clean up
			require.NoError(t, cm.Close())
		})
	})

	t.Run("failed load should panic", func(t *testing.T) {
		assert.Panics(t, func() {
			MustLoad[TypedConfig]("/nonexistent/config.json")
		})
	})

	t.Run("invalid JSON should panic", func(t *testing.T) {
		// Create a temporary config file with invalid JSON
		tmpDir := t.TempDir()
		configFile := filepath.Join(tmpDir, "invalid.json")
		invalidContent := `{"name":"test","port":}`
		err := os.WriteFile(configFile, []byte(invalidContent), 0644)
		require.NoError(t, err)

		assert.Panics(t, func() {
			MustLoad[TypedConfig](configFile)
		})
	})

	t.Run("multiple sources", func(t *testing.T) {
		tmpDir := t.TempDir()
		configFile1 := filepath.Join(tmpDir, "config1.json")
		configFile2 := filepath.Join(tmpDir, "config2.json")

		require.NoError(t, os.WriteFile(configFile1, []byte(`{"name":"base","port":8080}`), 0644))
		require.NoError(t, os.WriteFile(configFile2, []byte(`{"enabled":true}`), 0644))

		assert.NotPanics(t, func() {
			cm := MustLoad[TypedConfig](configFile1, configFile2)
			assert.NotNil(t, cm)

			config := cm.Get()
			assert.NotNil(t, config)
			assert.Equal(t, "base", config.Name)
			assert.Equal(t, 8080, config.Port)
			assert.True(t, config.Enabled)

			require.NoError(t, cm.Close())
		})
	})
}

func TestMustLoad_EmptyFile(t *testing.T) {
	// Create an empty config file
	tmpDir := t.TempDir()
	configFile := filepath.Join(tmpDir, "empty.json")
	err := os.WriteFile(configFile, []byte(`{}`), 0644)
	require.NoError(t, err)

	assert.NotPanics(t, func() {
		cm := MustLoad[TypedConfig](configFile)
		assert.NotNil(t, cm)

		// Verify config has zero values
		config := cm.Get()
		assert.NotNil(t, config)
		assert.Equal(t, "", config.Name)
		assert.Equal(t, 0, config.Port)
		assert.False(t, config.Enabled)

		// Clean up
		require.NoError(t, cm.Close())
	})
}
