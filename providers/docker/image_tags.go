package docker

import (
	"context"
	"fmt"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/client"
)

// retag adds the tags in want that aren't in have to the image, and removes
// the tags in have that aren't in want (untagging only: the image stays
// under its name).
func (p *Provider) retag(ctx context.Context, image string, have, want []string) error {
	if err := p.ensureClient(); err != nil {
		return err
	}
	for _, t := range want {
		if !containsString(have, t) {
			if _, err := p.client.ImageTag(ctx, client.ImageTagOptions{Source: image, Target: t}); err != nil {
				return fmt.Errorf("failed to tag %s as %s: %w", image, t, err)
			}
		}
	}
	for _, t := range have {
		if !containsString(want, t) && t != image {
			if _, err := p.client.ImageRemove(ctx, t, client.ImageRemoveOptions{}); err != nil && !cerrdefs.IsNotFound(err) {
				return fmt.Errorf("failed to remove tag %s: %w", t, err)
			}
		}
	}
	return nil
}
