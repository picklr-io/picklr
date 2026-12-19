package aws

import (
	"context"
	"errors"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ecr"
	ecrtypes "github.com/aws/aws-sdk-go-v2/service/ecr/types"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

func ecrTags(tags map[string]string) []ecrtypes.Tag {
	if len(tags) == 0 {
		return nil
	}
	return tagList(tags, func(k, v string) ecrtypes.Tag { return ecrtypes.Tag{Key: aws.String(k), Value: aws.String(v)} })
}

func (p *Provider) putLifecyclePolicy(ctx context.Context, repo, policy string) error {
	_, err := p.ecrClient.PutLifecyclePolicy(ctx, &ecr.PutLifecyclePolicyInput{RepositoryName: &repo, LifecyclePolicyText: &policy})
	if err != nil {
		return fmt.Errorf("failed to set lifecycle policy: %w", err)
	}
	return nil
}

// updateRepository changes a repository's tag mutability, scanning and
// lifecycle policy without deleting it and its images. Its tags change
// through its tagger (see withTags).
func (p *Provider) updateRepository(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired RepositoryConfig
	var state RepositoryState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	name := &state.RepositoryName
	if desired.ImageTagMutability != prior.ImageTagMutability {
		_, err := p.ecrClient.PutImageTagMutability(ctx, &ecr.PutImageTagMutabilityInput{
			RepositoryName: name, ImageTagMutability: ecrtypes.ImageTagMutability(desired.ImageTagMutability)})
		if err != nil {
			return nil, fmt.Errorf("failed to set image tag mutability: %w", err)
		}
	}
	if desired.ScanOnPush != prior.ScanOnPush {
		_, err := p.ecrClient.PutImageScanningConfiguration(ctx, &ecr.PutImageScanningConfigurationInput{
			RepositoryName: name, ImageScanningConfiguration: &ecrtypes.ImageScanningConfiguration{ScanOnPush: desired.ScanOnPush}})
		if err != nil {
			return nil, fmt.Errorf("failed to set scan on push: %w", err)
		}
	}
	if desired.LifecyclePolicy != prior.LifecyclePolicy {
		if desired.LifecyclePolicy == "" {
			_, err := p.ecrClient.DeleteLifecyclePolicy(ctx, &ecr.DeleteLifecyclePolicyInput{RepositoryName: name})
			var nf *ecrtypes.LifecyclePolicyNotFoundException
			if err != nil && !errors.As(err, &nf) {
				return nil, fmt.Errorf("failed to remove lifecycle policy: %w", err)
			}
		} else if err := p.putLifecyclePolicy(ctx, state.RepositoryName, desired.LifecyclePolicy); err != nil {
			return nil, err
		}
	}
	return unchanged(req)
}

// readRepositoryInputs reads a repository's live tag mutability and scanning,
// and its lifecycle policy when configured.
func readRepositoryInputs(p *Provider, ctx context.Context, name string, _, inputs map[string]any) (map[string]any, error) {
	out, err := p.ecrClient.DescribeRepositories(ctx, &ecr.DescribeRepositoriesInput{RepositoryNames: []string{name}})
	if err != nil {
		if ok, ferr := found(err); !ok && ferr == nil {
			return nil, nil
		}
		return nil, err
	}
	if len(out.Repositories) == 0 {
		return nil, nil
	}
	repo := out.Repositories[0]
	live := map[string]any{"image_tag_mutability": string(repo.ImageTagMutability)}
	if repo.ImageScanningConfiguration != nil {
		live["scan_on_push"] = repo.ImageScanningConfiguration.ScanOnPush
	}
	if recorded, ok := inputs["lifecycle_policy"].(string); ok && recorded != "" {
		pol, err := p.ecrClient.GetLifecyclePolicy(ctx, &ecr.GetLifecyclePolicyInput{RepositoryName: &name})
		var nf *ecrtypes.LifecyclePolicyNotFoundException
		switch {
		case errors.As(err, &nf):
			live["lifecycle_policy"] = nil
		case err != nil:
			return nil, err
		case !sameJSON(recorded, aws.ToString(pol.LifecyclePolicyText)):
			live["lifecycle_policy"] = aws.ToString(pol.LifecyclePolicyText)
		}
	}
	return live, nil
}

var ecrRepositoryTagger = tagger{
	resolve: fromState("arn"),
	set: func(p *Provider, ctx context.Context, arn string, tags map[string]string) error {
		_, err := p.ecrClient.TagResource(ctx, &ecr.TagResourceInput{ResourceArn: &arn, Tags: ecrTags(tags)})
		return err
	},
	remove: func(p *Provider, ctx context.Context, arn string, keys []string) error {
		_, err := p.ecrClient.UntagResource(ctx, &ecr.UntagResourceInput{ResourceArn: &arn, TagKeys: keys})
		return err
	},
	list: func(p *Provider, ctx context.Context, arn string) (map[string]string, error) {
		out, err := p.ecrClient.ListTagsForResource(ctx, &ecr.ListTagsForResourceInput{ResourceArn: &arn})
		if err != nil {
			return nil, err
		}
		return tagMap(out.Tags, func(t ecrtypes.Tag) *string { return t.Key }, func(t ecrtypes.Tag) *string { return t.Value }), nil
	},
}

func init() {
	registerTaggers(map[string]tagger{"aws:ECR.Repository": ecrRepositoryTagger})
}
