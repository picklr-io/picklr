package aws

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestEventTargetIDChanges(t *testing.T) {
	prior := []byte(`{"Rule":"r","Targets":[{"Id":"a","Arn":"arn:1"}]}`)
	assert.Empty(t, eventTargetIDChanges(prior, []byte(`{"Rule":"r","Targets":[{"Id":"a","Arn":"arn:2","Input":"{}"}]}`)))
	assert.Equal(t, []string{"Targets"}, eventTargetIDChanges(prior, []byte(`{"Rule":"r","Targets":[{"Id":"b","Arn":"arn:1"}]}`)))
}
