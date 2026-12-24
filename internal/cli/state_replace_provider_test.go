package cli

import (
	"testing"

	"github.com/picklr-io/picklr/internal/ir"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReplaceProvider(t *testing.T) {
	st := &ir.State{
		Resources: []*ir.ResourceState{
			{Type: "null_resource", Name: "a"},
			{Type: "null_resource", Name: "b", Provider: "null"},
			{Type: "aws:S3.Bucket", Name: "c", Provider: "aws"},
		},
		Data:      []*ir.ResourceState{{Type: "null_data", Name: "d", Provider: "null"}},
		Providers: map[string]any{"null": map[string]any{"x": "1"}},
	}
	res, err := replaceProvider(st, "null", "nil")
	require.NoError(t, err)
	assert.Equal(t, []string{"null_resource.a", "null_resource.b"}, res.Resources)
	assert.Equal(t, []string{"null_data.d"}, res.Data)
	assert.True(t, res.SettingsMoved)
	assert.Equal(t, "aws", st.Resources[2].Provider)
	assert.Equal(t, map[string]any{"nil": map[string]any{"x": "1"}}, st.Providers)

	_, err = replaceProvider(st, "aws", "aws")
	assert.ErrorContains(t, err, "the same")
	_, err = replaceProvider(st, "docker", "x")
	assert.ErrorContains(t, err, "nothing in state uses provider docker")

	st.Providers["aws"] = map[string]any{"region": "eu-west-1"}
	st.Providers["aws2"] = map[string]any{"region": "us-east-1"}
	_, err = replaceProvider(st, "aws", "aws2")
	assert.ErrorContains(t, err, "differ")
	assert.Equal(t, "aws", st.Resources[2].Provider, "a refusal changes nothing")
}
