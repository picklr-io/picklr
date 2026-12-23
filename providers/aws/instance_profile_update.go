package aws

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/iam"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

// profileRoles returns the names of the roles in an instance profile; found
// is false when the profile is gone.
func (p *Provider) profileRoles(ctx context.Context, name string) (roles []string, ok bool, err error) {
	out, err := p.iamClient.GetInstanceProfile(ctx, &iam.GetInstanceProfileInput{InstanceProfileName: aws.String(name)})
	if err != nil {
		if exists, ferr := found(err); !exists && ferr == nil {
			return nil, false, nil
		}
		return nil, false, err
	}
	for _, r := range out.InstanceProfile.Roles {
		roles = append(roles, aws.ToString(r.RoleName))
	}
	return roles, true, nil
}

// updateInstanceProfile swaps an instance profile's role: other roles are
// removed and the desired one added, so instances using the profile keep
// it. State records the applied role.
func (p *Provider) updateInstanceProfile(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired InstanceProfileConfig
	var state InstanceProfileState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	roles, ok, err := p.profileRoles(ctx, state.Name)
	if err != nil {
		return nil, fmt.Errorf("failed to read instance profile: %w", err)
	}
	if !ok {
		return nil, fmt.Errorf("instance profile %s not found", state.Name)
	}
	has := false
	for _, r := range roles {
		if r == desired.Role {
			has = true
			continue
		}
		if _, err := p.iamClient.RemoveRoleFromInstanceProfile(ctx, &iam.RemoveRoleFromInstanceProfileInput{
			InstanceProfileName: aws.String(state.Name), RoleName: aws.String(r),
		}); err != nil {
			return nil, fmt.Errorf("failed to remove role %s from instance profile: %w", r, err)
		}
	}
	if !has {
		if _, err := p.iamClient.AddRoleToInstanceProfile(ctx, &iam.AddRoleToInstanceProfileInput{
			InstanceProfileName: aws.String(state.Name), RoleName: aws.String(desired.Role),
		}); err != nil {
			return nil, fmt.Errorf("failed to add role to instance profile: %w", err)
		}
	}
	state.Role = desired.Role
	stateJSON, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	return &pb.ApplyResponse{NewStateJson: stateJSON}, nil
}

// readInstanceProfileInputs reads an instance profile's role. A referenced
// role is compared with the applied one recorded in state. A profile with
// no role, or more than one, reads as drift.
func readInstanceProfileInputs(p *Provider, ctx context.Context, name string, state, inputs map[string]any) (map[string]any, error) {
	roles, ok, err := p.profileRoles(ctx, name)
	if err != nil || !ok {
		return nil, err
	}
	live := ""
	if len(roles) == 1 {
		live = roles[0]
	}
	recorded, _ := inputs["role"].(string)
	if hasReference(recorded) {
		applied := stateAttrs(state).get("role")
		if applied == "" || live == applied {
			return map[string]any{}, nil
		}
	} else if live == recorded {
		return map[string]any{}, nil
	}
	return map[string]any{"role": live}, nil
}
