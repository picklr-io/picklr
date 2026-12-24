package logging

import (
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseLevel(t *testing.T) {
	for in, want := range map[string]slog.Level{
		"debug": slog.LevelDebug, "DEBUG": slog.LevelDebug, "info": slog.LevelInfo, "": slog.LevelInfo,
		"warn": slog.LevelWarn, "warning": slog.LevelWarn, "error": slog.LevelError,
	} {
		got, err := ParseLevel(in)
		require.NoError(t, err, in)
		assert.Equal(t, want, got, in)
	}
	_, err := ParseLevel("verbose")
	assert.ErrorContains(t, err, `unknown log level "verbose"`)
}

func TestConfigure(t *testing.T) {
	require.NoError(t, Configure("debug", ""))
	assert.True(t, IsDebug())
	require.NoError(t, Configure("info", ""))
	assert.False(t, IsDebug())
	assert.Error(t, Configure("loud", ""))
	assert.False(t, IsDebug(), "a rejected level leaves the logger alone")
}

func TestConfigureFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "logs", "picklr.jsonl")
	require.NoError(t, Configure("debug", path))
	Logger().Debug("hello", "n", 1)
	require.NoError(t, Close())
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	var line map[string]any
	require.NoError(t, json.Unmarshal(data, &line), string(data))
	assert.Equal(t, "hello", line["msg"])
	assert.Equal(t, "DEBUG", line["level"])
	assert.EqualValues(t, 1, line["n"])
	require.NoError(t, Configure("info", ""))
}
