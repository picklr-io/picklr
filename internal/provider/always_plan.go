package provider

import pb "github.com/picklr-io/picklr/pkg/proto/provider"

// AlwaysPlanner is implemented by compiled-in providers with resource types
// whose real inputs aren't all in their configuration (a docker_image's
// build context files), so the engine must ask them to plan even when the
// configured inputs match what was last applied.
type AlwaysPlanner interface {
	AlwaysPlan(resourceType string) bool
}

// AlwaysPlans reports whether p wants Plan called for resourceType even when
// its inputs are unchanged.
func AlwaysPlans(p pb.ProviderServer, resourceType string) bool {
	if lp, ok := p.(loggedProvider); ok {
		p = lp.ProviderServer
	}
	ap, ok := p.(AlwaysPlanner)
	return ok && ap.AlwaysPlan(resourceType)
}
