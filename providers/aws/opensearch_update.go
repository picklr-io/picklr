package aws

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/aws/aws-sdk-go-v2/service/opensearch"
	opensearchtypes "github.com/aws/aws-sdk-go-v2/service/opensearch/types"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

// updateOpenSearchDomain changes a domain's cluster and storage settings with
// UpdateDomainConfig. The configured keys are laid over the domain's live
// settings, so settings the configuration leaves out keep their values.
// OpenSearch applies the change with a blue/green deployment that keeps the
// domain's data and endpoint. Tags change through the domain's tagger (see
// withTags).
func (p *Provider) updateOpenSearchDomain(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired OpenSearchDomainConfig
	var state OpenSearchDomainState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	name := state.DomainName
	if name == "" {
		name = desired.DomainName
	}
	clusterChanged := desired.ClusterConfig != nil && !sameValue(prior.ClusterConfig, desired.ClusterConfig)
	ebsChanged := desired.EBSOptions != nil && !sameValue(prior.EBSOptions, desired.EBSOptions)
	if !clusterChanged && !ebsChanged {
		return unchanged(req)
	}
	current, err := p.opensearchClient.DescribeDomain(ctx, &opensearch.DescribeDomainInput{DomainName: &name})
	if err != nil {
		return nil, fmt.Errorf("failed to describe domain: %w", err)
	}
	input := &opensearch.UpdateDomainConfigInput{DomainName: &name}
	if clusterChanged {
		input.ClusterConfig = &opensearchtypes.ClusterConfig{}
		if err := overlay(current.DomainStatus.ClusterConfig, desired.ClusterConfig, input.ClusterConfig); err != nil {
			return nil, fmt.Errorf("invalid cluster_config: %w", err)
		}
	}
	if ebsChanged {
		input.EBSOptions = &opensearchtypes.EBSOptions{}
		if err := overlay(current.DomainStatus.EBSOptions, desired.EBSOptions, input.EBSOptions); err != nil {
			return nil, fmt.Errorf("invalid ebs_options: %w", err)
		}
	}
	if _, err := p.opensearchClient.UpdateDomainConfig(ctx, input); err != nil {
		return nil, fmt.Errorf("failed to update domain config: %w", err)
	}
	return unchanged(req)
}

// overlay writes base with the keys of settings laid over it into out.
// Keys match field names case-insensitively, as encoding/json does.
func overlay(base any, settings map[string]any, out any) error {
	merged := map[string]any{}
	if base != nil {
		if err := remarshal(base, &merged); err != nil {
			return err
		}
	}
	for k, v := range settings {
		for existing := range merged {
			if strings.EqualFold(existing, k) {
				delete(merged, existing)
			}
		}
		merged[k] = v
	}
	return remarshal(merged, out)
}

// liveSettings returns, for each key of recorded, the live value of the
// field with that name (case-insensitively), or nil when there is none.
func liveSettings(live any, recorded map[string]any) (map[string]any, error) {
	fields := map[string]any{}
	if live != nil {
		if err := remarshal(live, &fields); err != nil {
			return nil, err
		}
	}
	out := make(map[string]any, len(recorded))
	for k := range recorded {
		out[k] = nil
		for name, v := range fields {
			if strings.EqualFold(name, k) {
				out[k] = v
			}
		}
	}
	return out, nil
}

func sameValue(a, b any) bool {
	aj, _ := json.Marshal(a)
	bj, _ := json.Marshal(b)
	return string(aj) == string(bj)
}

// readOpenSearchDomainInputs reads the live values of the cluster and
// storage settings the configuration sets.
func readOpenSearchDomainInputs(p *Provider, ctx context.Context, name string, _, inputs map[string]any) (map[string]any, error) {
	out, err := p.opensearchClient.DescribeDomain(ctx, &opensearch.DescribeDomainInput{DomainName: &name})
	if err != nil {
		if ok, ferr := found(err); !ok && ferr == nil {
			return nil, nil
		}
		return nil, err
	}
	live := map[string]any{}
	if recorded, ok := inputs["cluster_config"].(map[string]any); ok {
		if live["cluster_config"], err = liveSettings(out.DomainStatus.ClusterConfig, recorded); err != nil {
			return nil, err
		}
	}
	if recorded, ok := inputs["ebs_options"].(map[string]any); ok {
		if live["ebs_options"], err = liveSettings(out.DomainStatus.EBSOptions, recorded); err != nil {
			return nil, err
		}
	}
	return live, nil
}
