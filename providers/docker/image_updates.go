package docker

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/moby/moby/client"

	"github.com/picklr-io/picklr/internal/logging"
)

// tagMoved reports whether a pulled image with keepUpdated now names
// another digest in its registry than the one state records. A registry
// that can't be asked is logged and counts as unchanged, so an outage
// doesn't block plans.
func (p *Provider) tagMoved(ctx context.Context, priorState, desiredConfig []byte) bool {
	var prior ImageState
	var desired ImageConfig
	if json.Unmarshal(priorState, &prior) != nil || json.Unmarshal(desiredConfig, &desired) != nil {
		return false
	}
	if !desired.KeepUpdated || desired.BuildContext != "" || prior.RepoDigest == "" || p.ensureClient() != nil {
		return false
	}
	auth, err := p.registryAuth(desired.Name)
	if err != nil {
		return false
	}
	res, err := p.client.DistributionInspect(ctx, desired.Name, client.DistributionInspectOptions{EncodedRegistryAuth: auth})
	if err != nil {
		logging.Logger().Warn("can't check the registry for a newer image", "image", desired.Name, "error", err)
		return false
	}
	recorded := prior.RepoDigest[strings.LastIndex(prior.RepoDigest, "@")+1:]
	return res.Descriptor.Digest.String() != recorded
}
