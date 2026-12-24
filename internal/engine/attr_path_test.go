package engine

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestLookupIn(t *testing.T) {
	m := map[string]any{
		"id":       "x",
		"ids":      []any{"a", "b"},
		"tags":     map[string]any{"Name": "web", "app.io/name": "shop"},
		"a.b":      "dotted",
		"nested":   []any{map[string]any{"cidr": "10.0.0.0/24"}},
		"settings": map[string]string{"mode": "fast"},
	}
	for attr, want := range map[string]any{
		"id":                  "x",
		"ids[1]":              "b",
		"tags.Name":           "web",
		`tags["app.io/name"]`: "shop",
		"a.b":                 "dotted",
		"nested[0].cidr":      "10.0.0.0/24",
		"settings.mode":       "fast",
	} {
		got, ok := lookupIn(m, attr)
		assert.True(t, ok, attr)
		assert.Equal(t, want, got, attr)
	}
	for _, attr := range []string{"missing", "ids[2]", "ids.x", "tags[0]", "id.x", "ids[", "tags..Name", `tags["Name]`} {
		_, ok := lookupIn(m, attr)
		assert.False(t, ok, attr)
	}
}
