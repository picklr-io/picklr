package cli

import (
	"context"
	"sync"

	"github.com/picklr-io/picklr/internal/ir"
	"github.com/picklr-io/picklr/internal/provider"
)

// refreshParallelism is how many resources a refresh reads at once. refresh
// and plan set it with --parallelism; apply uses its own --parallelism.
var refreshParallelism = 10

// resourceRead is what reading one resource in state found.
type resourceRead struct {
	res *ir.ResourceState
	// selected is false for resources --target leaves out; nothing was read.
	selected bool
	// noProvider is set when the resource's provider isn't loaded.
	noProvider error
	drift      DriftChange
	err        error
}

// readResources reads the selected resources in st from their providers,
// at most refreshParallelism at once, updating each in place
// (refreshResource). Results come back in state order.
func readResources(ctx context.Context, st *ir.State, registry *provider.Registry) []resourceRead {
	selected := refreshSelection(st)
	reads := make([]resourceRead, len(st.Resources))
	limit := refreshParallelism
	if limit < 1 {
		limit = 1
	}
	sem := make(chan struct{}, limit)
	var wg sync.WaitGroup
	for i, res := range st.Resources {
		reads[i] = resourceRead{res: res, selected: selected(res)}
		if !reads[i].selected {
			continue
		}
		prov, err := registry.Get(res.Provider)
		if err != nil {
			reads[i].noProvider = err
			continue
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(r *resourceRead) {
			defer wg.Done()
			defer func() { <-sem }()
			r.drift, r.err = refreshResource(ctx, r.res, prov)
		}(&reads[i])
	}
	wg.Wait()
	return reads
}
