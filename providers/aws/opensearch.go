package aws

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/opensearch"
	opensearchtypes "github.com/aws/aws-sdk-go-v2/service/opensearch/types"
	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

type OpenSearchDomainConfig struct {
	DomainName    string            `json:"domain_name"`
	EngineVersion string            `json:"engine_version"`
	ClusterConfig map[string]any    `json:"cluster_config"`
	EBSOptions    map[string]any    `json:"ebs_options"`
	Tags          map[string]string `json:"tags"`
}

type OpenSearchDomainState struct {
	DomainName string `json:"domain_name"`
	ARN        string `json:"arn"`
}

func (p *Provider) applyOpenSearchDomain(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	if req.DesiredConfigJson == nil {
		var prior OpenSearchDomainState
		if err := json.Unmarshal(req.PriorStateJson, &prior); err != nil {
			return nil, fmt.Errorf("failed to unmarshal prior: %w", err)
		}
		if prior.DomainName != "" {
			_, err := p.opensearchClient.DeleteDomain(ctx, &opensearch.DeleteDomainInput{
				DomainName: &prior.DomainName,
			})
			if err != nil {
				return nil, fmt.Errorf("failed to delete domain: %w", err)
			}
		}
		return &pb.ApplyResponse{}, nil
	}

	var desired OpenSearchDomainConfig
	if err := decodeDesired(req.DesiredConfigJson, &desired); err != nil {
		return nil, fmt.Errorf("failed to unmarshal desired: %w", err)
	}

	input := &opensearch.CreateDomainInput{DomainName: &desired.DomainName}
	if desired.EngineVersion != "" {
		input.EngineVersion = &desired.EngineVersion
	}
	// The mappings use the API's field names (e.g. instanceType, instanceCount),
	// which encoding/json matches case-insensitively to the SDK structs.
	if desired.ClusterConfig != nil {
		input.ClusterConfig = &opensearchtypes.ClusterConfig{}
		if err := remarshal(desired.ClusterConfig, input.ClusterConfig); err != nil {
			return nil, fmt.Errorf("invalid cluster_config: %w", err)
		}
	}
	if desired.EBSOptions != nil {
		input.EBSOptions = &opensearchtypes.EBSOptions{}
		if err := remarshal(desired.EBSOptions, input.EBSOptions); err != nil {
			return nil, fmt.Errorf("invalid ebs_options: %w", err)
		}
	}
	for k, v := range desired.Tags {
		input.TagList = append(input.TagList, opensearchtypes.Tag{Key: aws.String(k), Value: aws.String(v)})
	}
	_, err := p.opensearchClient.CreateDomain(ctx, input)
	if err != nil {
		return nil, fmt.Errorf("failed to create domain: %w", err)
	}

	newState := OpenSearchDomainState{DomainName: desired.DomainName}
	stateJSON, _ := json.Marshal(newState)
	return &pb.ApplyResponse{NewStateJson: stateJSON}, nil
}
