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
		"sha256":"98ea6e4f216f2fb4b69fff9b3a44842c38686ca685f3f55dc48c5d3fb1107be4"}`, string(res.StateJson))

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
