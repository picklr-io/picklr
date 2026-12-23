package aws

import (
	"context"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/iam"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

// updateServiceLinkedRole changes a service-linked role's description with
// UpdateRoleDescription; a removed description is cleared. Deleting a
// service-linked role is slow and fails while the service still uses it, so
// this avoids a replacement.
func (p *Provider) updateServiceLinkedRole(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired ServiceLinkedRoleConfig
	var state ServiceLinkedRoleState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	if aws.ToString(prior.Description) != aws.ToString(desired.Description) {
		if _, err := p.iamClient.UpdateRoleDescription(ctx, &iam.UpdateRoleDescriptionInput{
			RoleName: aws.String(state.Name), Description: aws.String(aws.ToString(desired.Description)),
		}); err != nil {
			return nil, fmt.Errorf("failed to update service linked role description: %w", err)
		}
	}
	return unchanged(req)
}

// readServiceLinkedRoleInputs reads a service-linked role's description.
func readServiceLinkedRoleInputs(p *Provider, ctx context.Context, name string, _, inputs map[string]any) (map[string]any, error) {
	out, err := p.iamClient.GetRole(ctx, &iam.GetRoleInput{RoleName: aws.String(name)})
	if err != nil {
		if ok, ferr := found(err); !ok && ferr == nil {
			return nil, nil
		}
		return nil, err
	}
	return map[string]any{"description": unlessDefault(aws.ToString(out.Role.Description), "", inputs["description"])}, nil
}
