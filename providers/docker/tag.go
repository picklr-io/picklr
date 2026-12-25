package docker

import (
	"context"
	"encoding/json"
	"fmt"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/client"
	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

// TagConfig is a docker_tag's configuration: the image to name, and the
// new name.
type TagConfig struct {
	Name        string `json:"name"`
	SourceImage string `json:"sourceImage"`
}

// TagState records the tag and the ID of the image it was given to, so a
// tag moved elsewhere, or a source that now names another image, can be
// noticed.
type TagState struct {
	Name          string `json:"name"`
	SourceImageID string `json:"source_image_id"`
}

func (p *Provider) applyTag(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	if req.DesiredConfigJson == nil {
		var prior TagState
		if err := json.Unmarshal(req.PriorStateJson, &prior); err != nil {
			return nil, fmt.Errorf("failed to unmarshal prior state: %w", err)
		}
		return &pb.ApplyResponse{}, p.untag(ctx, prior)
	}
	var desired TagConfig
	if err := json.Unmarshal(req.DesiredConfigJson, &desired); err != nil {
		return nil, fmt.Errorf("failed to unmarshal config: %w", err)
	}
	img, err := p.client.ImageInspect(ctx, desired.SourceImage)
	if err != nil {
		return nil, fmt.Errorf("source image %s: %w", desired.SourceImage, err)
	}
	if len(req.PriorStateJson) > 0 {
		// A replacement: the old name goes unless it is the name being set
		// again (tagging moves it).
		var prior TagState
		if json.Unmarshal(req.PriorStateJson, &prior) == nil && prior.Name != desired.Name {
			if err := p.untag(ctx, prior); err != nil {
				return nil, err
			}
		}
	}
	if _, err := p.client.ImageTag(ctx, client.ImageTagOptions{Source: img.ID, Target: desired.Name}); err != nil {
		return nil, fmt.Errorf("failed to tag %s as %s: %w", desired.SourceImage, desired.Name, err)
	}
	state, _ := json.Marshal(TagState{Name: desired.Name, SourceImageID: img.ID})
	return &pb.ApplyResponse{NewStateJson: state}, nil
}

// untag removes the tag if it still names the image it was given to,
// leaving the image to its other names. A tag already gone or moved to
// another image is left alone.
func (p *Provider) untag(ctx context.Context, prior TagState) error {
	if prior.Name == "" {
		return nil
	}
	img, err := p.client.ImageInspect(ctx, prior.Name)
	if cerrdefs.IsNotFound(err) || (err == nil && prior.SourceImageID != "" && img.ID != prior.SourceImageID) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("failed to inspect %s: %w", prior.Name, err)
	}
	if _, err := p.client.ImageRemove(ctx, prior.Name, client.ImageRemoveOptions{PruneChildren: false}); err != nil && !cerrdefs.IsNotFound(err) {
		return fmt.Errorf("failed to remove tag %s: %w", prior.Name, err)
	}
	return nil
}

// tagSourceMoved reports whether a docker_tag's source now names another
// image than the one it was given to (e.g. rebuilt outside Picklr). A
// source that can't be inspected counts as unchanged: apply reports it.
func (p *Provider) tagSourceMoved(ctx context.Context, priorState, desiredConfig []byte) bool {
	var prior TagState
	var desired TagConfig
	if json.Unmarshal(priorState, &prior) != nil || json.Unmarshal(desiredConfig, &desired) != nil || prior.SourceImageID == "" {
		return false
	}
	if p.ensureClient() != nil {
		return false
	}
	img, err := p.client.ImageInspect(ctx, desired.SourceImage)
	return err == nil && img.ID != prior.SourceImageID
}

// readTag reports a tag that is gone, or now names another image, as
// missing, so the next plan tags the image again.
func (p *Provider) readTag(ctx context.Context, state TagState) (bool, error) {
	img, err := p.client.ImageInspect(ctx, state.Name)
	if cerrdefs.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("failed to inspect %s: %w", state.Name, err)
	}
	return state.SourceImageID == "" || img.ID == state.SourceImageID, nil
}
