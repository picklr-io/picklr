package aws

import (
	"context"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/rds"
	rdstypes "github.com/aws/aws-sdk-go-v2/service/rds/types"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

// rdsParameterBatch is the most parameters ModifyDBParameterGroup and
// ResetDBParameterGroup accept in one call.
const rdsParameterBatch = 20

// modifyDBParameters sets parameters on a DB parameter group, in batches.
func (p *Provider) modifyDBParameters(ctx context.Context, group string, params []ParameterConfig) error {
	for start := 0; start < len(params); start += rdsParameterBatch {
		var batch []rdstypes.Parameter
		for _, param := range params[start:min(start+rdsParameterBatch, len(params))] {
			batch = append(batch, rdstypes.Parameter{
				ParameterName:  aws.String(param.Name),
				ParameterValue: aws.String(param.Value),
				ApplyMethod:    parameterApplyMethod(param.ApplyMethod),
			})
		}
		if _, err := p.rdsClient.ModifyDBParameterGroup(ctx, &rds.ModifyDBParameterGroupInput{
			DBParameterGroupName: &group,
			Parameters:           batch,
		}); err != nil {
			return fmt.Errorf("failed to modify db parameter group: %w", err)
		}
	}
	return nil
}

func parameterApplyMethod(m string) rdstypes.ApplyMethod {
	if m == "" {
		return rdstypes.ApplyMethodImmediate
	}
	return rdstypes.ApplyMethod(m)
}

// updateDBParameterGroup sets the parameters whose value or apply method
// changed and resets the ones removed from the configuration to the
// family's defaults. Tags change through the group's tagger (see withTags).
func (p *Provider) updateDBParameterGroup(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired DBParameterGroupConfig
	var state DBParameterGroupState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	set, reset := parameterChanges(prior.Parameters, desired.Parameters)
	if err := p.modifyDBParameters(ctx, state.Name, set); err != nil {
		return nil, err
	}
	for start := 0; start < len(reset); start += rdsParameterBatch {
		var batch []rdstypes.Parameter
		for _, param := range reset[start:min(start+rdsParameterBatch, len(reset))] {
			batch = append(batch, rdstypes.Parameter{
				ParameterName: aws.String(param.Name),
				ApplyMethod:   parameterApplyMethod(param.ApplyMethod),
			})
		}
		if _, err := p.rdsClient.ResetDBParameterGroup(ctx, &rds.ResetDBParameterGroupInput{
			DBParameterGroupName: &state.Name,
			Parameters:           batch,
		}); err != nil {
			return nil, fmt.Errorf("failed to reset db parameters: %w", err)
		}
	}
	return unchanged(req)
}

// parameterChanges returns the desired parameters that are new or changed,
// and the prior parameters no longer configured.
func parameterChanges(prior, desired []ParameterConfig) (set, reset []ParameterConfig) {
	old := map[string]ParameterConfig{}
	for _, param := range prior {
		old[param.Name] = param
	}
	kept := map[string]bool{}
	for _, param := range desired {
		kept[param.Name] = true
		if o, ok := old[param.Name]; !ok || o.Value != param.Value || o.ApplyMethod != param.ApplyMethod {
			set = append(set, param)
		}
	}
	for _, param := range prior {
		if !kept[param.Name] {
			reset = append(reset, param)
		}
	}
	return set, reset
}

// readDBParameterGroupInputs reads the values of the parameters set on the
// group (source "user"). A configured parameter keeps its recorded apply
// method, which AWS doesn't report for every parameter.
func readDBParameterGroupInputs(p *Provider, ctx context.Context, name string, _, inputs map[string]any) (map[string]any, error) {
	live := map[string]string{}
	var order []string
	pager := rds.NewDescribeDBParametersPaginator(p.rdsClient, &rds.DescribeDBParametersInput{
		DBParameterGroupName: &name,
		Source:               aws.String("user"),
	})
	for pager.HasMorePages() {
		out, err := pager.NextPage(ctx)
		if err != nil {
			if ok, ferr := found(err); !ok && ferr == nil {
				return nil, nil
			}
			return nil, err
		}
		for _, param := range out.Parameters {
			n := aws.ToString(param.ParameterName)
			live[n] = aws.ToString(param.ParameterValue)
			order = append(order, n)
		}
	}
	recorded, _ := inputs["parameters"].([]any)
	if len(live) == 0 && inputs["parameters"] == nil {
		return map[string]any{}, nil
	}
	params := []any{}
	seen := map[string]bool{}
	for _, r := range recorded {
		m, ok := r.(map[string]any)
		if !ok {
			continue
		}
		n, _ := m["name"].(string)
		v, ok := live[n]
		if !ok {
			continue
		}
		seen[n] = true
		params = append(params, map[string]any{"name": n, "value": v, "applyMethod": m["applyMethod"]})
	}
	for _, n := range order {
		if !seen[n] {
			params = append(params, map[string]any{"name": n, "value": live[n], "applyMethod": string(rdstypes.ApplyMethodImmediate)})
		}
	}
	return map[string]any{"parameters": params}, nil
}

// updateDBSubnetGroup changes a subnet group's description and subnets with
// ModifyDBSubnetGroup, which always takes the full subnet list.
func (p *Provider) updateDBSubnetGroup(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired DBSubnetGroupConfig
	var state DBSubnetGroupState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	if _, err := p.rdsClient.ModifyDBSubnetGroup(ctx, &rds.ModifyDBSubnetGroupInput{
		DBSubnetGroupName:        &state.Name,
		DBSubnetGroupDescription: desired.description(),
		SubnetIds:                desired.SubnetIds,
	}); err != nil {
		return nil, fmt.Errorf("failed to modify db subnet group: %w", err)
	}
	return unchanged(req)
}

// readDBSubnetGroupInputs reads a subnet group's description (when
// configured) and subnets, unless they are references.
func readDBSubnetGroupInputs(p *Provider, ctx context.Context, name string, _, inputs map[string]any) (map[string]any, error) {
	out, err := p.rdsClient.DescribeDBSubnetGroups(ctx, &rds.DescribeDBSubnetGroupsInput{DBSubnetGroupName: &name})
	if err != nil {
		if ok, ferr := found(err); !ok && ferr == nil {
			return nil, nil
		}
		return nil, err
	}
	if len(out.DBSubnetGroups) == 0 {
		return nil, nil
	}
	g := out.DBSubnetGroups[0]
	live := map[string]any{}
	if inputs["description"] != nil {
		live["description"] = aws.ToString(g.DBSubnetGroupDescription)
	}
	if !hasReference(inputs["subnet_ids"]) {
		var ids []string
		for _, s := range g.Subnets {
			ids = append(ids, aws.ToString(s.SubnetIdentifier))
		}
		live["subnet_ids"] = liveList(ids, inputs["subnet_ids"])
	}
	return live, nil
}
