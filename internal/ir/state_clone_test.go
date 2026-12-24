package ir

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestStateClone(t *testing.T) {
	s := &State{
		Serial:    3,
		Resources: []*ResourceState{{Type: "t", Name: "a", Inputs: map[string]any{"tags": map[string]any{"k": "v"}, "list": []any{"x"}}}},
		Outputs:   map[string]any{"o": "1"},
	}
	c := s.Clone()
	assert.Equal(t, s, c)
	c.Resources[0].Inputs["tags"].(map[string]any)["k"] = "changed"
	c.Resources[0].Inputs["list"].([]any)[0] = "y"
	c.Resources = append(c.Resources, &ResourceState{Name: "b"})
	c.Outputs["o"] = "2"
	assert.Equal(t, "v", s.Resources[0].Inputs["tags"].(map[string]any)["k"])
	assert.Equal(t, "x", s.Resources[0].Inputs["list"].([]any)[0])
	assert.Len(t, s.Resources, 1)
	assert.Equal(t, "1", s.Outputs["o"])
	assert.Nil(t, (*State)(nil).Clone())
}
