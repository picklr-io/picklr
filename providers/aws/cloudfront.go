package aws

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudfront"
	"github.com/aws/aws-sdk-go-v2/service/cloudfront/types"
	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

type DistributionConfig struct {
	Enabled               bool                   `json:"enabled"`
	PriceClass            string                 `json:"price_class"`
	DefaultCacheBehavior  DefaultCacheBehavior   `json:"default_cache_behavior"`
	OrderedCacheBehaviors []OrderedCacheBehavior `json:"ordered_cache_behaviors"`
	Origins               []Origin               `json:"origins"`
}

type DefaultCacheBehavior struct {
	TargetOriginID       string   `json:"target_origin_id"`
	ViewerProtocolPolicy string   `json:"viewer_protocol_policy"`
	AllowedMethods       []string `json:"allowed_methods"`
}

type OrderedCacheBehavior struct {
	PathPattern          string   `json:"path_pattern"`
	TargetOriginID       string   `json:"target_origin_id"`
	ViewerProtocolPolicy string   `json:"viewer_protocol_policy"`
	AllowedMethods       []string `json:"allowed_methods"`
}

type Origin struct {
	DomainName string `json:"domain_name"`
	OriginID   string `json:"origin_id"`
}

type DistributionState struct {
	ID     string `json:"id"`
	ARN    string `json:"arn"`
	Domain string `json:"domain"`
	ETag   string `json:"etag"`
}

func (p *Provider) applyDistribution(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	if req.DesiredConfigJson == nil {
		var prior DistributionState
		if err := json.Unmarshal(req.PriorStateJson, &prior); err != nil {
			return nil, fmt.Errorf("failed to unmarshal prior state: %w", err)
		}
		if prior.ID != "" {
			if err := p.deleteDistribution(ctx, prior.ID); err != nil {
				return nil, err
			}
		}
		return &pb.ApplyResponse{}, nil
	}

	var desired DistributionConfig
	if err := decodeDesired(req.DesiredConfigJson, &desired); err != nil {
		return nil, fmt.Errorf("failed to unmarshal desired: %w", err)
	}

	cfg := &types.DistributionConfig{
		CallerReference: aws.String(fmt.Sprintf("picklr-%d", time.Now().UnixNano())),
		Comment:         aws.String("Created by Picklr"),
	}
	setDistributionConfig(cfg, desired)
	resp, err := p.cloudfrontClient.CreateDistribution(ctx, &cloudfront.CreateDistributionInput{DistributionConfig: cfg})
	if err != nil {
		return nil, fmt.Errorf("failed to create distribution: %w", err)
	}

	newState := DistributionState{
		ID:     *resp.Distribution.Id,
		ARN:    *resp.Distribution.ARN,
		Domain: *resp.Distribution.DomainName,
		ETag:   *resp.ETag,
	}
	stateJSON, _ := json.Marshal(newState)

	return &pb.ApplyResponse{NewStateJson: stateJSON}, nil
}

// setDistributionConfig writes the settings Picklr manages into cfg, keeping
// the rest (caller reference, comment, logging, aliases, ...).
func setDistributionConfig(cfg *types.DistributionConfig, desired DistributionConfig) {
	var origins []types.Origin
	for _, o := range desired.Origins {
		origins = append(origins, types.Origin{
			Id:         aws.String(o.OriginID),
			DomainName: aws.String(o.DomainName),
			CustomOriginConfig: &types.CustomOriginConfig{
				HTTPPort:             aws.Int32(80),
				HTTPSPort:            aws.Int32(443),
				OriginProtocolPolicy: types.OriginProtocolPolicyHttpOnly, // Defaulting for simplicity
			},
		})
	}
	var behaviors []types.CacheBehavior
	for _, cb := range desired.OrderedCacheBehaviors {
		behaviors = append(behaviors, types.CacheBehavior{
			PathPattern:          aws.String(cb.PathPattern),
			TargetOriginId:       aws.String(cb.TargetOriginID),
			ViewerProtocolPolicy: types.ViewerProtocolPolicy(cb.ViewerProtocolPolicy),
			AllowedMethods:       allowedMethods(cb.AllowedMethods),
			MinTTL:               aws.Int64(0),
			ForwardedValues:      noForwarding(),
			TrustedSigners: &types.TrustedSigners{
				Enabled:  aws.Bool(false),
				Quantity: aws.Int32(0),
			},
		})
	}
	cfg.Enabled = aws.Bool(desired.Enabled)
	if desired.PriceClass != "" {
		cfg.PriceClass = types.PriceClass(desired.PriceClass)
	}
	cfg.Origins = &types.Origins{Quantity: aws.Int32(int32(len(origins))), Items: origins}
	cfg.DefaultCacheBehavior = &types.DefaultCacheBehavior{
		TargetOriginId:       aws.String(desired.DefaultCacheBehavior.TargetOriginID),
		ViewerProtocolPolicy: types.ViewerProtocolPolicy(desired.DefaultCacheBehavior.ViewerProtocolPolicy),
		AllowedMethods:       allowedMethods(desired.DefaultCacheBehavior.AllowedMethods),
		MinTTL:               aws.Int64(0),
		ForwardedValues:      noForwarding(),
	}
	cfg.CacheBehaviors = &types.CacheBehaviors{Quantity: aws.Int32(int32(len(behaviors))), Items: behaviors}
}

func allowedMethods(names []string) *types.AllowedMethods {
	var methods []types.Method
	for _, m := range names {
		methods = append(methods, types.Method(m))
	}
	return &types.AllowedMethods{
		Quantity: aws.Int32(int32(len(methods))),
		Items:    methods,
		CachedMethods: &types.CachedMethods{
			Quantity: aws.Int32(2),
			Items:    []types.Method{types.MethodGet, types.MethodHead},
		},
	}
}

func noForwarding() *types.ForwardedValues {
	return &types.ForwardedValues{
		Cookies:     &types.CookiePreference{Forward: types.ItemSelectionNone},
		QueryString: aws.Bool(false),
	}
}
