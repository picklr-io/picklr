package engine

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/picklr-io/picklr/internal/ir"
	"github.com/picklr-io/picklr/internal/provider"
	pb "github.com/picklr-io/picklr/pkg/proto/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// concurrencyProvider records the most Apply calls running at once.
type concurrencyProvider struct {
	pb.UnimplementedProviderServer
	mu      sync.Mutex
	running int
	max     int
}

func (p *concurrencyProvider) Apply(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	p.mu.Lock()
	p.running++
	if p.running > p.max {
		p.max = p.running
	}
	p.mu.Unlock()
	time.Sleep(20 * time.Millisecond)
	p.mu.Lock()
	p.running--
	p.mu.Unlock()
	return &pb.ApplyResponse{NewStateJson: []byte(`{}`)}, nil
}

func TestApplyParallelism(t *testing.T) {
	for _, tc := range []struct{ parallelism, want int }{{0, 10}, {1, 1}, {3, 3}} {
		t.Run(fmt.Sprint(tc.parallelism), func(t *testing.T) {
			fake := &concurrencyProvider{}
			reg := provider.NewRegistry()
			reg.Register("fake", fake)
			eng := NewEngine(reg)
			eng.Parallelism = tc.parallelism

			plan := &ir.Plan{Summary: &ir.PlanSummary{}}
			for i := 0; i < 12; i++ {
				name := fmt.Sprintf("r%d", i)
				plan.Changes = append(plan.Changes, &ir.ResourceChange{
					Address: "fake_thing." + name,
					Action:  "CREATE",
					Desired: &ir.Resource{Type: "fake_thing", Name: name, Provider: "fake", Properties: map[string]any{}},
				})
			}
			_, err := eng.ApplyPlan(context.Background(), plan, &ir.State{Version: 1})
			require.NoError(t, err)
			assert.Equal(t, tc.want, fake.max)
		})
	}
}
