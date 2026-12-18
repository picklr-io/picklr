package changes

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestKeys(t *testing.T) {
	prior := []byte(`{"name":"a","size":1,"tags":{"env":"dev"},"gone":"x","nil":null}`)
	desired := []byte(`{"name":"a","size":2,"tags":{"env":"prod"},"new":true}`)
	keys, err := Keys(prior, desired)
	require.NoError(t, err)
	assert.Equal(t, []string{"gone", "new", "size", "tags"}, keys)

	keys, err = Keys(desired, desired)
	require.NoError(t, err)
	assert.Empty(t, keys)
}

func TestOutside(t *testing.T) {
	assert.Equal(t, []string{"name"}, Outside([]string{"name", "tags"}, map[string]bool{"tags": true}))
	assert.Nil(t, Outside([]string{"tags"}, map[string]bool{"tags": true}))
}
