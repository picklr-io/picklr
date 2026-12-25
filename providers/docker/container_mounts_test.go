package docker

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestContainerMounts(t *testing.T) {
	mounts, err := containerMounts([]MountConfig{
		{Type: "bind", Source: "./data", Target: "/data", ReadOnly: true},
		{Type: "tmpfs", Target: "/cache", TmpfsSize: 1 << 20},
	})
	require.NoError(t, err)
	abs, _ := filepath.Abs("./data")
	assert.Equal(t, abs, mounts[0].Source)
	assert.Equal(t, int64(1<<20), mounts[1].TmpfsOptions.SizeBytes)

	_, err = containerMounts([]MountConfig{{Type: "tmpfs", Source: "x", Target: "/t"}})
	assert.ErrorContains(t, err, "takes no source")
	_, err = containerMounts([]MountConfig{{Type: "volume", Target: "/v"}})
	assert.ErrorContains(t, err, "needs a source")

	live := map[string]any{"mounts": liveMounts(mounts)}
	in := `{"mounts":[{"type":"bind","source":"./data","target":"/data","readOnly":true},{"type":"tmpfs","target":"/cache","tmpfsSize":1048576}]}`
	out, err := mergeLive([]byte(in), live)
	require.NoError(t, err)
	assert.JSONEq(t, in, string(out), "a relative bind source matches its absolute path")

	out, err = mergeLive([]byte(`{"mounts":[{"type":"bind","source":"./data","target":"/data"}]}`), live)
	require.NoError(t, err)
	assert.Contains(t, string(out), `"readOnly":true`, "a read-only flag that differs is drift")
}
