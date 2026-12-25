package docker

import (
	"context"
	"fmt"
	"strings"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/client"
)

// retag tags the image with every tag in want (again, too: a tag removed or
// moved to another image outside Picklr comes back), and removes the tags in
// have that aren't in want (untagging only: the image stays under its name).
func (p *Provider) retag(ctx context.Context, image string, have, want []string) error {
	if err := p.ensureClient(); err != nil {
		return err
	}
	for _, t := range want {
		if _, err := p.client.ImageTag(ctx, client.ImageTagOptions{Source: image, Target: t}); err != nil {
			return fmt.Errorf("failed to tag %s as %s: %w", image, t, err)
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

// newTags returns the tags in want that aren't in have.
func newTags(have, want []string) []string {
	var out []string
	for _, t := range want {
		if !containsString(have, t) {
			out = append(out, t)
		}
	}
	return out
}

// pushImage pushes each reference with the credentials for its registry and
// returns the image's registry digest for its name (name@sha256:...), or ""
// when the daemon reports none.
func (p *Provider) pushImage(ctx context.Context, image string, refs []string) (string, error) {
	for _, ref := range refs {
		auth, err := p.registryAuth(ref)
		if err != nil {
			return "", fmt.Errorf("failed to encode registry credentials: %w", err)
		}
		resp, err := p.client.ImagePush(ctx, ref, client.ImagePushOptions{RegistryAuth: auth})
		if err != nil {
			return "", fmt.Errorf("failed to push %s: %w", ref, err)
		}
		err = readStream(resp)
		resp.Close()
		if err != nil {
			return "", fmt.Errorf("failed to push %s: %w", ref, err)
		}
	}
	inspect, err := p.client.ImageInspect(ctx, image)
	if err != nil {
		return "", fmt.Errorf("failed to inspect pushed image: %w", err)
	}
	return repoDigest(inspect.RepoDigests, image), nil
}

// repoDigest returns the entry of an image's RepoDigests for its repository
// (name@sha256:...), or "".
func repoDigest(digests []string, image string) string {
	repo := image
	if i := strings.LastIndex(repo, ":"); i > strings.LastIndex(repo, "/") {
		repo = repo[:i]
	}
	for _, d := range digests {
		if strings.HasPrefix(d, repo+"@") {
			return d
		}
	}
	return ""
}
