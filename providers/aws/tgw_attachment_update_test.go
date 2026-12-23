package aws

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSubnetChanges(t *testing.T) {
	add, remove := subnetChanges([]string{"a", "b"}, []string{"b", "c"})
	assert.Equal(t, []string{"c"}, add)
	assert.Equal(t, []string{"a"}, remove)
	add, remove = subnetChanges([]string{"a"}, []string{"a"})
	assert.Empty(t, add)
	assert.Empty(t, remove)
}
