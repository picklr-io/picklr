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
}
