package cli

import (
	"fmt"
	"strings"
	"testing"

	"github.com/picklr-io/picklr/internal/ir"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func bigPlan(n int, value string) *ir.Plan {
	plan := &ir.Plan{Summary: &ir.PlanSummary{Create: n}}
	for i := range n {
		plan.Changes = append(plan.Changes, &ir.ResourceChange{
			Address: fmt.Sprintf("null_resource.r%d", i),
			Action:  "CREATE",
			Desired: &ir.Resource{Type: "null_resource", Name: fmt.Sprintf("r%d", i), Properties: map[string]any{"v": value}},
		})
	}
	return plan
}

func TestPlanMarkdownShortens(t *testing.T) {
	var b strings.Builder
	require.NoError(t, renderPlanMarkdown(bigPlan(3, "x"), &b))
	assert.Contains(t, b.String(), "<details>")

	// Too long with attribute diffs: one line per change.
	b.Reset()
	require.NoError(t, renderPlanMarkdown(bigPlan(50, strings.Repeat("y", 2000)), &b))
	assert.LessOrEqual(t, b.Len(), markdownLimit)
	assert.NotContains(t, b.String(), "<details>")
	assert.Contains(t, b.String(), "- <code>+ null_resource.r49</code> will be created")
	assert.Contains(t, b.String(), "Attribute changes are left out")

	// Too many changes even so: the first ones and a count.
	b.Reset()
	require.NoError(t, renderPlanMarkdown(bigPlan(5000, "z"), &b))
	assert.LessOrEqual(t, b.Len(), markdownLimit)
	assert.Contains(t, b.String(), "more change(s): the plan is too long for a comment")
	assert.Contains(t, b.String(), "### Picklr plan: 5000 to add")
}

func TestPlanMarkdownEscapes(t *testing.T) {
	plan := bigPlan(1, "has ``` fences")
	plan.Changes[0].Address = "null_resource.<b>"
	var b strings.Builder
	require.NoError(t, renderPlanMarkdown(plan, &b))
	assert.Contains(t, b.String(), "<code>+ null_resource.&lt;b&gt;</code>")
	assert.Contains(t, b.String(), "````diff\n", "the fence outgrows the value's backticks")
}

func TestPlanMarkdownMasksSensitive(t *testing.T) {
	plan := bigPlan(1, "hunter2")
	plan.Changes[0].Desired.Properties = map[string]any{"password": "hunter2"}
	plan.Changes[0].Desired.SensitiveProperties = []string{"password"}
	var b strings.Builder
	require.NoError(t, renderPlanMarkdown(plan, &b))
	assert.NotContains(t, b.String(), "hunter2")
}
