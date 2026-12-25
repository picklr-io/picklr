package engine

import (
	"testing"

	"github.com/picklr-io/picklr/internal/ir"
	"github.com/stretchr/testify/assert"
)

func TestProviderMoved(t *testing.T) {
	res := &ir.Resource{Provider: "aws.west"}
	assert.True(t, providerMoved(&ir.ResourceState{Provider: "aws"}, res))
	assert.False(t, providerMoved(&ir.ResourceState{Provider: "aws.west"}, res))
	// State written before providers were recorded isn't a move.
	assert.False(t, providerMoved(&ir.ResourceState{}, res))
}
