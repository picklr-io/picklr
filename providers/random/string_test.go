package random

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRandomChars(t *testing.T) {
	s, err := randomChars(CharsConfig{Length: 40, Lower: true, Numeric: true, MinNumeric: 5})
	require.NoError(t, err)
	assert.Len(t, s, 40)
	digits := 0
	for _, r := range s {
		assert.True(t, strings.ContainsRune(lowerChars+numericChars, r), "%q", r)
		if strings.ContainsRune(numericChars, r) {
			digits++
		}
	}
	assert.GreaterOrEqual(t, digits, 5)

	s, err = randomChars(CharsConfig{Length: 8, Special: true, OverrideSpecial: "-_"})
	require.NoError(t, err)
	assert.Equal(t, "", strings.Trim(s, "-_"))

	_, err = randomChars(CharsConfig{Length: 8})
	assert.ErrorContains(t, err, "no character classes")
	_, err = randomChars(CharsConfig{Length: 2, Lower: true, Upper: true, MinLower: 2, MinUpper: 1})
	assert.ErrorContains(t, err, "more than length 2")
	_, err = randomChars(CharsConfig{Length: 4, Lower: true, MinUpper: 1})
	assert.ErrorContains(t, err, "minUpper needs upper")
}

func TestRandomStringLifecycle(t *testing.T) {
	ctx := context.Background()
	p := New()
	cfg := []byte(`{"length":12,"lower":true,"upper":false,"numeric":true,"special":false}`)
	plan, err := p.Plan(ctx, &pb.PlanRequest{Type: "random_string", DesiredConfigJson: cfg})
	require.NoError(t, err)
	assert.Equal(t, pb.PlanResponse_CREATE, plan.Action)
	res, err := p.Apply(ctx, &pb.ApplyRequest{Type: "random_string", DesiredConfigJson: cfg})
	require.NoError(t, err)
	var st StringState
	require.NoError(t, json.Unmarshal(res.NewStateJson, &st))
	assert.Len(t, st.Result, 12)

	plan, err = p.Plan(ctx, &pb.PlanRequest{Type: "random_string", DesiredConfigJson: cfg, PriorInputsJson: cfg, PriorStateJson: res.NewStateJson})
	require.NoError(t, err)
	assert.Equal(t, pb.PlanResponse_NOOP, plan.Action)

	changed := []byte(`{"length":12,"lower":true,"upper":false,"numeric":true,"special":false,"triggers":{"db":"v2"}}`)
	plan, err = p.Plan(ctx, &pb.PlanRequest{Type: "random_string", DesiredConfigJson: changed, PriorInputsJson: cfg, PriorStateJson: res.NewStateJson})
	require.NoError(t, err)
	assert.Equal(t, pb.PlanResponse_REPLACE, plan.Action)
	assert.Equal(t, []string{"triggers"}, plan.RequiresReplace)

	read, err := p.Read(ctx, &pb.ReadRequest{Type: "random_string", CurrentStateJson: res.NewStateJson})
	require.NoError(t, err)
	assert.True(t, read.Exists)
	assert.JSONEq(t, string(res.NewStateJson), string(read.NewStateJson))
}
