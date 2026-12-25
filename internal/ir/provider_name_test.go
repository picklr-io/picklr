package ir

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestProviderName(t *testing.T) {
	assert.Equal(t, "aws", ProviderName("aws", ""))
	assert.Equal(t, "aws.west", ProviderName("aws", "west"))
	// Already folded: loading a configuration twice doesn't stack aliases.
	assert.Equal(t, "aws.west", ProviderName("aws.west", "west"))

	assert.Equal(t, "aws", BaseProvider("aws.west"))
	assert.Equal(t, "null", BaseProvider("null"))
}
