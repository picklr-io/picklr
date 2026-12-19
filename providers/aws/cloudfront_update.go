package aws

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudfront"
	"github.com/aws/aws-sdk-go-v2/service/cloudfront/types"
	"github.com/aws/smithy-go"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

// distributionDeployTimeout bounds the wait for a disabled distribution to
// finish deploying before it can be deleted.
const distributionDeployTimeout = 30 * time.Minute

// updateDistribution applies the managed settings to the distribution's
// current configuration with UpdateDistribution, using the ETag CloudFront
// returns with it, so the distribution keeps its ID and domain name.
// CloudFront then deploys the change to its edge locations in the
// background.
func (p *Provider) updateDistribution(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired DistributionConfig
	var state DistributionState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	current, err := p.cloudfrontClient.GetDistributionConfig(ctx, &cloudfront.GetDistributionConfigInput{Id: &state.ID})
	if err != nil {
		return nil, fmt.Errorf("failed to get distribution config: %w", err)
	}
	cfg := current.DistributionConfig
	setDistributionConfig(cfg, desired)
	out, err := p.cloudfrontClient.UpdateDistribution(ctx, &cloudfront.UpdateDistributionInput{
		Id: &state.ID, IfMatch: current.ETag, DistributionConfig: cfg,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to update distribution: %w", err)
	}
	state.ETag = aws.ToString(out.ETag)
	stateJSON, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	return &pb.ApplyResponse{NewStateJson: stateJSON}, nil
}

// deleteDistribution deletes a distribution, first disabling it and waiting
// for the change to deploy when CloudFront refuses to delete an enabled one.
func (p *Provider) deleteDistribution(ctx context.Context, id string) error {
	current, err := p.cloudfrontClient.GetDistributionConfig(ctx, &cloudfront.GetDistributionConfigInput{Id: &id})
	if err != nil {
		if ok, ferr := found(err); !ok && ferr == nil {
			return nil
		}
		return fmt.Errorf("failed to get distribution config: %w", err)
	}
	_, err = p.cloudfrontClient.DeleteDistribution(ctx, &cloudfront.DeleteDistributionInput{Id: &id, IfMatch: current.ETag})
	var ae smithy.APIError
	if err == nil || !errors.As(err, &ae) || ae.ErrorCode() != "DistributionNotDisabled" {
		if err != nil {
			return fmt.Errorf("failed to delete distribution: %w", err)
		}
		return nil
	}
	cfg := current.DistributionConfig
	cfg.Enabled = aws.Bool(false)
	upd, err := p.cloudfrontClient.UpdateDistribution(ctx, &cloudfront.UpdateDistributionInput{
		Id: &id, IfMatch: current.ETag, DistributionConfig: cfg,
	})
	if err != nil {
		return fmt.Errorf("failed to disable distribution before deleting it: %w", err)
	}
	err = cloudfront.NewDistributionDeployedWaiter(p.cloudfrontClient).Wait(ctx,
		&cloudfront.GetDistributionInput{Id: &id}, distributionDeployTimeout)
	if err != nil {
		return fmt.Errorf("failed to wait for disabled distribution to deploy: %w", err)
	}
	if _, err := p.cloudfrontClient.DeleteDistribution(ctx, &cloudfront.DeleteDistributionInput{Id: &id, IfMatch: upd.ETag}); err != nil {
		return fmt.Errorf("failed to delete distribution: %w", err)
	}
	return nil
}

// readDistributionInputs reads a distribution's live managed settings.
// Method lists keep their recorded order when they hold the same methods,
// since CloudFront doesn't preserve it.
func readDistributionInputs(p *Provider, ctx context.Context, id string, _, inputs map[string]any) (map[string]any, error) {
	out, err := p.cloudfrontClient.GetDistributionConfig(ctx, &cloudfront.GetDistributionConfigInput{Id: &id})
	if err != nil {
		if ok, ferr := found(err); !ok && ferr == nil {
			return nil, nil
		}
		return nil, err
	}
	cfg := out.DistributionConfig
	origins := []any{}
	if cfg.Origins != nil {
		for _, o := range cfg.Origins.Items {
			origins = append(origins, map[string]any{
				"domain_name": aws.ToString(o.DomainName),
				"origin_id":   aws.ToString(o.Id),
			})
		}
	}
	live := map[string]any{
		"enabled":     aws.ToBool(cfg.Enabled),
		"price_class": string(cfg.PriceClass),
		"origins":     origins,
	}
	recordedDefault, _ := inputs["default_cache_behavior"].(map[string]any)
	if d := cfg.DefaultCacheBehavior; d != nil {
		live["default_cache_behavior"] = map[string]any{
			"target_origin_id":       aws.ToString(d.TargetOriginId),
			"viewer_protocol_policy": string(d.ViewerProtocolPolicy),
			"allowed_methods":        liveMethods(d.AllowedMethods, recordedDefault["allowed_methods"]),
		}
	}
	behaviors := []any{}
	recorded, _ := inputs["ordered_cache_behaviors"].([]any)
	if cfg.CacheBehaviors != nil {
		for i, cb := range cfg.CacheBehaviors.Items {
			var recordedMethods any
			if i < len(recorded) {
				if r, ok := recorded[i].(map[string]any); ok {
					recordedMethods = r["allowed_methods"]
				}
			}
			behaviors = append(behaviors, map[string]any{
				"path_pattern":           aws.ToString(cb.PathPattern),
				"target_origin_id":       aws.ToString(cb.TargetOriginId),
				"viewer_protocol_policy": string(cb.ViewerProtocolPolicy),
				"allowed_methods":        liveMethods(cb.AllowedMethods, recordedMethods),
			})
		}
	}
	if len(behaviors) > 0 || inputs["ordered_cache_behaviors"] != nil {
		live["ordered_cache_behaviors"] = behaviors
	}
	return live, nil
}

func liveMethods(methods *types.AllowedMethods, recorded any) []any {
	var live []string
	if methods != nil {
		for _, m := range methods.Items {
			live = append(live, string(m))
		}
	}
	var rec []string
	if list, ok := recorded.([]any); ok {
		for _, m := range list {
			if s, ok := m.(string); ok {
				rec = append(rec, s)
			}
		}
	}
	a, b := slices.Clone(live), slices.Clone(rec)
	slices.Sort(a)
	slices.Sort(b)
	if slices.Equal(a, b) {
		live = rec
	}
	out := make([]any, len(live))
	for i, m := range live {
		out[i] = m
	}
	return out
}
