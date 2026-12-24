package cli

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/picklr-io/picklr/internal/ir"
	"github.com/picklr-io/picklr/internal/provider"
	pb "github.com/picklr-io/picklr/pkg/proto/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// slowReader records the most Read calls running at once. Resources named
// gone-* no longer exist; bad-* fail to read.
type slowReader struct {
	pb.UnimplementedProviderServer
	mu      sync.Mutex
	running int
	max     int
}

func (p *slowReader) Read(ctx context.Context, req *pb.ReadRequest) (*pb.ReadResponse, error) {
	p.mu.Lock()
	p.running++
	if p.running > p.max {
		p.max = p.running
	}
	p.mu.Unlock()
	time.Sleep(15 * time.Millisecond)
	p.mu.Lock()
	p.running--
	p.mu.Unlock()
	switch {
	case strings.HasPrefix(req.Id, "gone-"):
		return &pb.ReadResponse{Exists: false}, nil
	case strings.HasPrefix(req.Id, "bad-"):
		return nil, fmt.Errorf("access denied")
	}
	return &pb.ReadResponse{Exists: true, NewStateJson: []byte(fmt.Sprintf(`{"id":%q}`, req.Id))}, nil
}

func slowState(names ...string) *ir.State {
	st := &ir.State{}
	for _, n := range names {
		st.Resources = append(st.Resources, &ir.ResourceState{
			Type: "fake_thing", Name: n, Provider: "fake",
			Outputs: map[string]any{"id": n},
		})
	}
	return st
}

func TestReadResourcesParallelism(t *testing.T) {
	defer func(v int) { refreshParallelism = v }(refreshParallelism)
	for _, n := range []int{1, 4} {
		p := &slowReader{}
		reg := provider.NewRegistry()
		reg.Register("fake", p)
		var names []string
		for i := 0; i < 12; i++ {
			names = append(names, fmt.Sprintf("r%02d", i))
		}
		st := slowState(names...)
		refreshParallelism = n
		reads := readResources(context.Background(), st, reg)
		assert.Equal(t, n, p.max, "parallelism %d", n)
		require.Len(t, reads, 12)
		for i, r := range reads {
			assert.Equal(t, names[i], r.res.Name, "results keep state order")
			assert.NoError(t, r.err)
		}
	}
}

func TestRefreshAllOrderAndResults(t *testing.T) {
	defer func(v int) { refreshParallelism = v }(refreshParallelism)
	refreshParallelism = 3
	reg := provider.NewRegistry()
	reg.Register("fake", &slowReader{})
	st := slowState("a", "gone-b", "c", "bad-d", "e")

	var out strings.Builder
	res := refreshAll(context.Background(), st, reg, &out)
	assert.Equal(t, 1, res.deleted)

	var names []string
	for _, r := range st.Resources {
		names = append(names, r.Name)
	}
	assert.Equal(t, []string{"a", "c", "bad-d", "e"}, names, "deleted resource dropped, order kept")

	text := out.String()
	assert.Less(t, strings.Index(text, "fake_thing.a: OK"), strings.Index(text, "fake_thing.gone-b: DELETED"))
	assert.Less(t, strings.Index(text, "fake_thing.gone-b: DELETED"), strings.Index(text, "fake_thing.c: OK"))
	assert.Contains(t, text, "fake_thing.bad-d: ERROR (access denied)")

	var statuses []string
	for _, e := range res.resources {
		statuses = append(statuses, e.Address+"="+e.Status)
	}
	assert.Equal(t, []string{"fake_thing.a=ok", "fake_thing.gone-b=deleted", "fake_thing.c=ok", "fake_thing.bad-d=error", "fake_thing.e=ok"}, statuses)
	assert.Equal(t, "access denied", res.resources[3].Error)
}

func TestRefreshReadFailures(t *testing.T) {
	reg := provider.NewRegistry()
	reg.Register("fake", &slowReader{})

	st := slowState("a", "bad-b")
	st.Resources = append(st.Resources, &ir.ResourceState{Type: "other_thing", Name: "c", Provider: "missing"})
	var out strings.Builder
	res := refreshAll(context.Background(), st, reg, &out)
	assert.Equal(t, []string{"fake_thing.bad-b", "other_thing.c"}, res.failed)
	err := readFailure(res.failed)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "2 resource(s) or data source(s) could not be read: fake_thing.bad-b, other_thing.c")
	assert.NoError(t, readFailure(nil))

	// plan/apply --refresh stop instead of planning against stale state.
	_, err = refreshStateInPlace(context.Background(), slowState("a", "bad-b"), reg)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "fake_thing.bad-b (access denied)")

	drifted, err := refreshStateInPlace(context.Background(), slowState("a", "gone-b"), reg)
	require.NoError(t, err)
	require.Len(t, drifted, 1)
	assert.True(t, drifted[0].Deleted)

	// refresh-only plans refuse too.
	_, err = refreshOnlyPlan(context.Background(), slowState("bad-x"), reg, &out)
	assert.Error(t, err)
}
