package aws

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSetChanges(t *testing.T) {
	add, remove := setChanges([]string{"a", "b"}, []string{"b", "c"})
	assert.Equal(t, []string{"c"}, add)
	assert.Equal(t, []string{"a"}, remove)
	add, remove = setChanges(nil, nil)
	assert.Empty(t, add)
	assert.Empty(t, remove)
}
