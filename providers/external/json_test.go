package external

import (
	"context"
	"encoding/json"
	"testing"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func readJSON(t *testing.T, cfg map[string]any) (map[string]any, error) {
	t.Helper()
	in, err := json.Marshal(cfg)
	require.NoError(t, err)
	resp, err := New().ReadData(context.Background(), &pb.ReadDataRequest{Type: "external_data", ConfigJson: in})
	if err != nil {
		return nil, err
	}
	var out map[string]any
	require.NoError(t, json.Unmarshal(resp.StateJson, &out))
	return out, nil
}

func TestJSONResult(t *testing.T) {
	dir := t.TempDir()
	script(t, dir, `cat >/dev/null; echo '{"subnets":[{"id":"subnet-1","az":"a"}],"count":1,"public":false}'`)
	out, err := readJSON(t, map[string]any{"program": []any{"./lookup.sh"}, "workingDir": dir, "resultFormat": "json"})
	require.NoError(t, err)
	assert.Equal(t, map[string]any{
		"subnets": []any{map[string]any{"id": "subnet-1", "az": "a"}},
		"count":   1.0,
		"public":  false,
	}, out["result_json"])
	assert.NotContains(t, out, "result")

	// The flat format still refuses anything but strings.
	_, err = readJSON(t, map[string]any{"program": []any{"./lookup.sh"}, "workingDir": dir})
	assert.ErrorContains(t, err, "every value must be a string")

	script(t, dir, `cat >/dev/null; echo 'not json'`)
	_, err = readJSON(t, map[string]any{"program": []any{"./lookup.sh"}, "workingDir": dir, "resultFormat": "json"})
	assert.ErrorContains(t, err, "must print JSON")
	var perm interface{ Permanent() bool }
	require.ErrorAs(t, err, &perm)
	assert.True(t, perm.Permanent())

	_, err = readJSON(t, map[string]any{"program": []any{"./lookup.sh"}, "workingDir": dir, "resultFormat": "xml"})
	assert.ErrorContains(t, err, "unknown resultFormat")
}
