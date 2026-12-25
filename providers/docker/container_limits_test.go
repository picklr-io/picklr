package docker

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMergeLive_Ulimits(t *testing.T) {
	limits := containerUlimits(map[string]UlimitConfig{"nproc": {Soft: 100, Hard: 200}, "nofile": {Soft: 1024, Hard: 2048}})
	require.Len(t, limits, 2)
	assert.Equal(t, "nofile", limits[0].Name)

	live := map[string]any{"ulimits": liveUlimits(limits), "shmSize": int64(1 << 27)}
	in := `{"ulimits":{"nofile":{"soft":1024,"hard":2048}},"shmSize":134217728}`
	out, err := mergeLive([]byte(in), live)
	require.NoError(t, err)
	assert.JSONEq(t, in, string(out))

	out, err = mergeLive([]byte(`{"ulimits":{"nofile":{"soft":10,"hard":20},"core":{"soft":0,"hard":0}},"shmSize":1}`), live)
	require.NoError(t, err)
	assert.JSONEq(t, `{"ulimits":{"nofile":{"soft":1024,"hard":2048}},"shmSize":134217728}`, string(out))
}
