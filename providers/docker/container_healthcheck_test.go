package docker

import (
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMergeLive_Healthcheck(t *testing.T) {
	live := map[string]any{"healthcheck": liveHealthcheck(&container.HealthConfig{
		Test:          []string{"CMD", "true"},
		Interval:      time.Minute,
		Timeout:       30 * time.Second,
		Retries:       3,
		StartInterval: time.Second,
	})}
	in := `{"healthcheck":{"test":["CMD","true"],"interval":"1m","timeout":"30s","startPeriod":"0s","retries":3,"startInterval":"1s"}}`
	out, err := mergeLive([]byte(in), live)
	require.NoError(t, err)
	assert.JSONEq(t, in, string(out), "1m and 1m0s are the same interval")

	out, err = mergeLive([]byte(`{"healthcheck":{"test":["CMD","false"],"interval":"1m","timeout":"30s","startPeriod":"0s","retries":3}}`), live)
	require.NoError(t, err)
	assert.Contains(t, string(out), `"test":["CMD","true"]`)
	assert.Contains(t, string(out), `"startInterval":"1s"`)

	out, err = mergeLive([]byte(`{"healthcheck":{"test":["CMD","true"],"interval":"30s"}}`), map[string]any{"healthcheck": liveHealthcheck(nil)})
	require.NoError(t, err)
	assert.JSONEq(t, `{"healthcheck":null}`, string(out), "a removed healthcheck is drift")
}

func TestHealthcheckDisabled(t *testing.T) {
	assert.Equal(t, map[string]any{"disable": true}, liveHealthcheck(&container.HealthConfig{Test: []string{"NONE"}}))

	rec := map[string]any{"disable": true}
	assert.Equal(t, rec, matchHealthcheck(rec, map[string]any{"disable": true}))
	live := map[string]any{"test": []any{"CMD", "true"}, "interval": "30s", "timeout": "30s", "startPeriod": "0s", "retries": 3}
	assert.Equal(t, live, matchHealthcheck(rec, live), "the image's check is back")
	assert.Equal(t, rec, matchHealthcheck(live, rec), "a check turned off outside Picklr")
}
