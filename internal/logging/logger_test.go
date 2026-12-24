package logging

import (
	"log/slog"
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
	require.NoError(t, Configure("debug"))
	assert.True(t, IsDebug())
	require.NoError(t, Configure("info"))
	assert.False(t, IsDebug())
	assert.Error(t, Configure("loud"))
	assert.False(t, IsDebug(), "a rejected level leaves the logger alone")
}
