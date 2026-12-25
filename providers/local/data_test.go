package local

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLocalFileData(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f")
	require.NoError(t, os.WriteFile(path, []byte("hi\n"), 0o644))
	cfg, _ := json.Marshal(map[string]string{"path": path})
	res, err := New().ReadData(context.Background(), &pb.ReadDataRequest{Type: "local_file_data", ConfigJson: cfg})
	require.NoError(t, err)
	assert.JSONEq(t, `{"content":"hi\n","content_base64":"aGkK","size":3,
		"sha256":"98ea6e4f216f2fb4b69fff9b3a44842c38686ca685f3f55dc48c5d3fb1107be4",
		"content_md5":"764efa883dda1e11db47671c4a3bbd9e",
		"content_sha1":"55ca6286e3e4f4fba5d0448333fa99fc5a404a73",
		"content_sha256":"98ea6e4f216f2fb4b69fff9b3a44842c38686ca685f3f55dc48c5d3fb1107be4",
		"content_sha512":"d78abb0542736865f94704521609c230dac03a2f369d043ac212d6933b91410e06399e37f9c5cc88436a31737330c1c8eccb2c2f9f374d62f716432a32d50fac",
		"content_base64sha256":"mOpuTyFvL7S2n/+bOkSELDhobKaF8/VdxIxdP7EQe+Q=",
		"content_base64sha512":"14q7BUJzaGX5RwRSFgnCMNrAOi82nQQ6whLWkzuRQQ4GOZ43+cXMiENqMXNzMMHI7MssL583TWL3FkMqMtUPrA=="}`, string(res.StateJson))

	require.NoError(t, os.WriteFile(path, []byte{0xff, 0}, 0o644))
	res, err = New().ReadData(context.Background(), &pb.ReadDataRequest{Type: "local_file_data", ConfigJson: cfg})
	require.NoError(t, err)
	assert.Contains(t, string(res.StateJson), `"content":""`, "not text")

	missing, _ := json.Marshal(map[string]string{"path": path + ".missing"})
	_, err = New().ReadData(context.Background(), &pb.ReadDataRequest{Type: "local_file_data", ConfigJson: missing})
	assert.ErrorContains(t, err, "reading "+path+".missing")
}

func TestFileDataDecode(t *testing.T) {
	dir := t.TempDir()
	yamlPath := filepath.Join(dir, "settings.yaml")
	require.NoError(t, os.WriteFile(yamlPath, []byte("replicas: 3\nzones: [a, b]\n"), 0o644))
	cfg, _ := json.Marshal(map[string]string{"path": yamlPath, "decode": "yaml"})
	res, err := New().ReadData(context.Background(), &pb.ReadDataRequest{Type: "local_file_data", ConfigJson: cfg})
	require.NoError(t, err)
	var out map[string]any
	require.NoError(t, json.Unmarshal(res.StateJson, &out))
	assert.Equal(t, map[string]any{"replicas": 3.0, "zones": []any{"a", "b"}}, out["decoded"])

	cfg, _ = json.Marshal(map[string]string{"path": yamlPath, "decode": "json"})
	_, err = New().ReadData(context.Background(), &pb.ReadDataRequest{Type: "local_file_data", ConfigJson: cfg})
	assert.ErrorContains(t, err, "decoding JSON")
}
