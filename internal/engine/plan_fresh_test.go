package engine

import (
	"testing"

	"github.com/picklr-io/picklr/internal/ir"
	"github.com/stretchr/testify/assert"
)

func TestCheckPlanFresh(t *testing.T) {
	serial := func(n int) *int { return &n }

	assert.NoError(t, CheckPlanFresh(&ir.Plan{}, &ir.State{Serial: 3}), "plans without metadata pass")
	assert.NoError(t, CheckPlanFresh(&ir.Plan{Metadata: &ir.PlanMetadata{}}, &ir.State{Serial: 3}), "legacy plans pass")

	fresh := &ir.Plan{Metadata: &ir.PlanMetadata{StateLineage: "a", StateSerial: serial(3)}}
	assert.NoError(t, CheckPlanFresh(fresh, &ir.State{Lineage: "a", Serial: 3}))

	err := CheckPlanFresh(fresh, &ir.State{Lineage: "a", Serial: 4})
	assert.ErrorContains(t, err, "stale")

	err = CheckPlanFresh(fresh, &ir.State{Lineage: "b", Serial: 3})
	assert.ErrorContains(t, err, "different state")
}
