package cli

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestMigratedName(t *testing.T) {
	assert.Equal(t, "db", migratedName("db", nil, 0, 1))
	assert.Equal(t, "web[0]", migratedName("web", float64(0), 0, 2))
	assert.Equal(t, "web[1]", migratedName("web", float64(1), 1, 2))
	assert.Equal(t, `each["a.b"]`, migratedName("each", "a.b", 0, 1))
	// Old states without index_key: numbered by position.
	assert.Equal(t, "web[1]", migratedName("web", nil, 1, 2))
}
