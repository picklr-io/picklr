package aws

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestParameterChanges(t *testing.T) {
	prior := []ParameterConfig{
		{Name: "a", Value: "1", ApplyMethod: "immediate"},
		{Name: "b", Value: "2", ApplyMethod: "immediate"},
		{Name: "c", Value: "3", ApplyMethod: "immediate"},
	}
	desired := []ParameterConfig{
		{Name: "a", Value: "1", ApplyMethod: "immediate"},
		{Name: "b", Value: "2", ApplyMethod: "pending-reboot"},
		{Name: "d", Value: "4", ApplyMethod: "immediate"},
	}
	set, reset := parameterChanges(prior, desired)
	assert.Equal(t, []ParameterConfig{desired[1], desired[2]}, set)
	assert.Equal(t, []ParameterConfig{prior[2]}, reset)
}
