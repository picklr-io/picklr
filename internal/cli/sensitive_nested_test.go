package cli

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestMaskValuesNested(t *testing.T) {
	values := map[string]any{"outputs": map[string]any{"pw": "x", "a.b": "y", "id": "1"}, "serial": 2}
	m := maskValues(values, []string{"outputs.pw", `outputs["a.b"]`, "outputs.missing"})
	assert.Equal(t, map[string]any{"pw": sensitiveValue, "a.b": sensitiveValue, "id": "1"}, m["outputs"])
	assert.Equal(t, "x", values["outputs"].(map[string]any)["pw"], "the original is left alone")
	assert.Equal(t, values, maskValues(values, []string{"outputs.missing"}))
}
