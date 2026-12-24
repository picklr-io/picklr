package cli

import (
	"testing"

	"github.com/picklr-io/picklr/internal/ir"
	"github.com/stretchr/testify/assert"
)

func TestMaskedPlanLeavesPlanIntact(t *testing.T) {
	plan := &ir.Plan{Changes: []*ir.ResourceChange{{
		Address: "aws:RDS.Instance.db",
		Action:  "UPDATE",
		Desired: &ir.Resource{Properties: map[string]any{"master_user_password": "new", "size": 20}},
		Prior:   &ir.Resource{Properties: map[string]any{"master_user_password": "old", "size": 10}},
		Diff: map[string]*ir.PropertyDiff{
			"master_user_password": {Before: "old", After: "new", Action: "update", Sensitive: true},
			"size":                 {Before: 10, After: 20, Action: "update"},
		},
	}}}

	m := maskedPlan(plan).Changes[0]
	assert.Equal(t, sensitiveValue, m.Desired.Properties["master_user_password"])
	assert.Equal(t, sensitiveValue, m.Prior.Properties["master_user_password"])
	assert.Equal(t, sensitiveValue, m.Diff["master_user_password"].Before)
	assert.Equal(t, 20, m.Desired.Properties["size"])
	assert.Equal(t, 10, m.Diff["size"].Before)

	c := plan.Changes[0]
	assert.Equal(t, "new", c.Desired.Properties["master_user_password"], "the plan apply uses keeps real values")
	assert.Equal(t, "old", c.Diff["master_user_password"].Before)
}
