package aws

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/efs"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

// mountTargetGroupsRemoved forces a new mount target when its security
// groups are removed: EFS needs at least one, and only picks the VPC's
// default group on create.
func mountTargetGroupsRemoved(prior, desired []byte) []string {
	var a, b MountTargetConfig
	if json.Unmarshal(prior, &a) != nil || json.Unmarshal(desired, &b) != nil {
		return nil
	}
	if len(a.SecurityGroups) > 0 && len(b.SecurityGroups) == 0 {
		return []string{"security_groups"}
	}
	return nil
}

// updateMountTarget changes a mount target's security groups with
// ModifyMountTargetSecurityGroups, keeping its IP address and the clients
// mounted through it. State records the applied groups.
func (p *Provider) updateMountTarget(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired MountTargetConfig
	var state MountTargetState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	if len(desired.SecurityGroups) > 0 {
		if _, err := p.efsClient.ModifyMountTargetSecurityGroups(ctx, &efs.ModifyMountTargetSecurityGroupsInput{
			MountTargetId: aws.String(state.ID), SecurityGroups: desired.SecurityGroups,
		}); err != nil {
			return nil, fmt.Errorf("failed to modify mount target security groups: %w", err)
		}
	}
	state.SecurityGroups = desired.SecurityGroups
	stateJSON, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	return &pb.ApplyResponse{NewStateJson: stateJSON}, nil
}

// readMountTargetInputs reads a mount target's security groups when the
// configuration sets them. Referenced groups are compared with the applied
// ones recorded in state.
func readMountTargetInputs(p *Provider, ctx context.Context, id string, state, inputs map[string]any) (map[string]any, error) {
	if inputs["security_groups"] == nil {
		return map[string]any{}, nil
	}
	out, err := p.efsClient.DescribeMountTargetSecurityGroups(ctx, &efs.DescribeMountTargetSecurityGroupsInput{MountTargetId: aws.String(id)})
	if err != nil {
		if ok, ferr := found(err); !ok && ferr == nil {
			return nil, nil
		}
		return nil, err
	}
	if !hasReference(inputs["security_groups"]) {
		return map[string]any{"security_groups": liveList(out.SecurityGroups, inputs["security_groups"])}, nil
	}
	var applied MountTargetState
	if err := remarshal(state, &applied); err != nil {
		return nil, err
	}
	if applied.SecurityGroups == nil || sameStringSet(out.SecurityGroups, applied.SecurityGroups) {
		return map[string]any{}, nil
	}
	return map[string]any{"security_groups": liveList(out.SecurityGroups, nil)}, nil
}
