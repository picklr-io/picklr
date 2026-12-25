package provider

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestLoadProvider_Alias checks that another configuration of a compiled-in
// provider gets an instance of its own.
func TestLoadProvider_Alias(t *testing.T) {
	r := NewRegistry()
	require.NoError(t, r.LoadProvider("aws"))
	require.NoError(t, r.LoadProvider("aws.west"))
	assert.NotSame(t, r.providers["aws"], r.providers["aws.west"])
	_, err := r.Get("aws.west")
	assert.NoError(t, err)
}
