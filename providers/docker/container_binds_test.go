package docker

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMergeLive_LoggingVolumesSecrets(t *testing.T) {
	data, err := filepath.Abs("./data")
	require.NoError(t, err)
	key, err := filepath.Abs("key.txt")
	require.NoError(t, err)
	binds := []string{data + ":/data", "cache:/cache:ro", key + ":/run/secrets/key:ro"}
	live := map[string]any{
		"volumes": binds,
		"secrets": binds,
		"logging": map[string]any{"driver": "json-file", "options": map[string]string{"max-size": "10m", "max-file": "3"}},
	}
	in := `{"volumes":["./data:/data","cache:/cache:ro"],"secrets":[{"source":"key","target":"/run/secrets/key","file":"key.txt"}],"logging":{"driver":"json-file","options":{"max-size":"10m"}}}`
	out, err := mergeLive([]byte(in), live)
	require.NoError(t, err)
	assert.JSONEq(t, in, string(out))

	out, err = mergeLive([]byte(`{"volumes":["other:/other"],"secrets":[{"source":"x","target":"/x","file":"x.txt"}],"logging":{"driver":"local"}}`), live)
	require.NoError(t, err)
	assert.Contains(t, string(out), `"volumes":["`+data+`:/data"`)
	assert.Contains(t, string(out), `"file":""`, "a secret no longer bound is drift")
	assert.Contains(t, string(out), `"driver":"json-file"`)
}

func TestMergeLive_NetworkOptionsImageTags(t *testing.T) {
	out, err := mergeLive([]byte(`{"attachable":true,"options":{"com.docker.network.driver.mtu":"1400"}}`),
		map[string]any{"attachable": true, "options": map[string]string{"com.docker.network.driver.mtu": "1400", "other": "x"}})
	require.NoError(t, err)
	assert.JSONEq(t, `{"attachable":true,"options":{"com.docker.network.driver.mtu":"1400"}}`, string(out))

	out, err = mergeLive([]byte(`{"tags":["app:latest","app:edge"]}`), map[string]any{"tags": []string{"app:1", "app:latest"}})
	require.NoError(t, err)
	assert.JSONEq(t, `{"tags":["app:1","app:latest"]}`, string(out), "a tag removed outside Picklr is drift")
}
