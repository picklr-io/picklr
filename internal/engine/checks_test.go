package engine

import (
	"testing"

	"github.com/picklr-io/picklr/internal/ir"
	"github.com/stretchr/testify/assert"
)

func TestTestCondition(t *testing.T) {
	str := func(s string) *string { return &s }
	cases := []struct {
		value any
		cond  ir.Condition
		ok    bool
	}{
		{"x", ir.Condition{}, true},
		{"", ir.Condition{}, false},
		{nil, ir.Condition{}, false},
		{[]any{}, ir.Condition{}, false},
		{float64(3), ir.Condition{Equals: 3}, true},
		{"a", ir.Condition{Equals: "b"}, false},
		{"a", ir.Condition{NotEquals: "a"}, false},
		{"running", ir.Condition{Matches: str("^run")}, true},
		{float64(42), ir.Condition{Matches: str("^4")}, true},
		{"b", ir.Condition{OneOf: []any{"a", "b"}}, true},
		{"c", ir.Condition{OneOf: []any{"a", "b"}}, false},
		{"a", ir.Condition{Equals: "a", NotEquals: "a"}, false},
	}
	for _, c := range cases {
		ok, _ := TestCondition(c.value, c.cond)
		assert.Equal(t, c.ok, ok, "%v %+v", c.value, c.cond)
	}
	_, why := TestCondition("a", ir.Condition{Equals: "b", Message: str("nope")})
	assert.Equal(t, "nope", why)
}

func TestEvaluateChecks(t *testing.T) {
	state := &ir.State{Resources: []*ir.ResourceState{{
		Type: "null_resource", Name: "a",
		Outputs:   map[string]any{"id": "1", "password": "hunter2"},
		Sensitive: []string{"password"},
	}}}
	checks := []*ir.Check{
		{Name: "id", Value: "ptr://null_resource/a/id", Condition: ir.Condition{Equals: "1"}},
		{Name: "pending", Value: "ptr://null_resource/b/id"},
		{Name: "missing", Value: "ptr://null_resource/c/id"},
		{Name: "secret", Value: "ptr://null_resource/a/password", Condition: ir.Condition{Equals: "x"}},
	}
	res := EvaluateChecks(checks, state, map[string]bool{"null_resource.b": true})
	assert.Equal(t, "pass", res[0].Status)
	assert.Equal(t, "unknown", res[1].Status)
	assert.Equal(t, "known after apply", res[1].Message)
	assert.Equal(t, "unknown", res[2].Status)
	assert.Equal(t, "fail", res[3].Status)
	assert.Nil(t, res[3].Value)
	assert.NotContains(t, res[3].Message, "hunter2")
}

func TestTestPostconditions(t *testing.T) {
	res := &ir.Resource{Type: "null_resource", Name: "a", Lifecycle: &ir.Lifecycle{Postconditions: []*ir.Postcondition{
		{Attribute: "status", Condition: ir.Condition{Equals: "up"}},
		{Attribute: "password", Condition: ir.Condition{Equals: "x"}},
	}}}
	rs := &ir.ResourceState{Outputs: map[string]any{"status": "up", "password": "hunter2"}, Sensitive: []string{"password"}}
	err := testPostconditions("null_resource.a", res, rs)
	assert.ErrorContains(t, err, "password: the (sensitive) value")
	assert.NotContains(t, err.Error(), "hunter2")

	rs.Outputs["status"] = "down"
	assert.ErrorContains(t, testPostconditions("null_resource.a", res, rs), `status: "down" is not "up"`)
	assert.NoError(t, testPostconditions("null_resource.a", &ir.Resource{}, rs))
}

func TestSensitiveAttributePaths(t *testing.T) {
	assert.True(t, sensitiveAttribute([]string{"outputs.pw"}, `outputs["pw"]`))
	assert.True(t, sensitiveAttribute([]string{`outputs["pw"]`}, "outputs.pw.inner"))
	assert.True(t, sensitiveAttribute([]string{`outputs["a.b"]`}, `outputs["a.b"]`))
	assert.False(t, sensitiveAttribute([]string{"outputs.pw"}, "outputs.pwd"))
}
