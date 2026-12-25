package external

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

func read(t *testing.T, cfg map[string]any) (map[string]string, error) {
	t.Helper()
	in, err := json.Marshal(cfg)
	require.NoError(t, err)
	resp, err := New().ReadData(context.Background(), &pb.ReadDataRequest{Type: "external_data", ConfigJson: in})
	if err != nil {
		return nil, err
	}
	var out struct {
		Result map[string]string `json:"result"`
	}
	require.NoError(t, json.Unmarshal(resp.StateJson, &out))
	return out.Result, nil
}

func script(t *testing.T, dir, body string) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "lookup.sh"), []byte("#!/bin/sh\n"+body), 0o755))
}

func TestProgramResult(t *testing.T) {
	dir := t.TempDir()
	// Echo the query back with an extra key, from the working directory.
	script(t, dir, `q=$(cat); printf '{"query":%s,"dir":"%s"}' "$(printf '%s' "$q" | sed 's/"/\\"/g' | sed 's/^/"/;s/$/"/')" "$(basename "$PWD")"`)
	out, err := read(t, map[string]any{"program": []any{"./lookup.sh"}, "query": map[string]any{"env": "dev"}, "workingDir": dir})
	require.NoError(t, err)
	assert.Equal(t, `{"env":"dev"}`, out["query"])
	assert.Equal(t, filepath.Base(dir), out["dir"])
}

func TestProgramFailures(t *testing.T) {
	dir := t.TempDir()
	cfg := map[string]any{"program": []any{"./lookup.sh"}, "workingDir": dir}

	script(t, dir, "echo 'no such image' >&2; exit 3\n")
	_, err := read(t, cfg)
	assert.ErrorContains(t, err, "exited with status 3:\nno such image")
	var perm interface{ Permanent() bool }
	require.ErrorAs(t, err, &perm)
	assert.True(t, perm.Permanent())

	script(t, dir, "echo not json\n")
	_, err = read(t, cfg)
	assert.ErrorContains(t, err, "must print a JSON object of strings:\nnot json")

	script(t, dir, `echo '{"count":3}'`+"\n")
	_, err = read(t, cfg)
	assert.ErrorContains(t, err, `printed "count" as a number`)

	script(t, dir, "exec sleep 5\n")
	cfg["timeoutSeconds"] = 1
	_, err = read(t, cfg)
	assert.ErrorContains(t, err, "timed out after 1s")

	_, err = read(t, map[string]any{"program": []any{"picklr-no-such-program"}})
	assert.ErrorContains(t, err, "running picklr-no-such-program")
}
