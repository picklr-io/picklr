package aws

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/iam"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

// policyEntities are the users, roles and groups a managed policy is
// attached to.
type policyEntities struct {
	Users, Roles, Groups []string
}

// livePolicyEntities lists everything a managed policy is attached to.
func (p *Provider) livePolicyEntities(ctx context.Context, arn string) (policyEntities, error) {
	var e policyEntities
	paginator := iam.NewListEntitiesForPolicyPaginator(p.iamClient, &iam.ListEntitiesForPolicyInput{PolicyArn: aws.String(arn)})
	for paginator.HasMorePages() {
		page, err := paginator.NextPage(ctx)
		if err != nil {
			return e, err
		}
		for _, u := range page.PolicyUsers {
			e.Users = append(e.Users, aws.ToString(u.UserName))
		}
		for _, r := range page.PolicyRoles {
			e.Roles = append(e.Roles, aws.ToString(r.RoleName))
		}
		for _, g := range page.PolicyGroups {
			e.Groups = append(e.Groups, aws.ToString(g.GroupName))
		}
	}
	return e, nil
}

// updatePolicyAttachment attaches the policy to the users, roles and
// groups that are new and detaches it from the ones that are no longer
// listed, diffed against the live attachments, so members that stay keep
// the policy throughout. Like the attachment itself, this is exclusive: the
// policy ends up attached to exactly the listed members. State records the
// applied members.
func (p *Provider) updatePolicyAttachment(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired PolicyAttachmentConfig
	var state PolicyAttachmentState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	arn := aws.String(state.PolicyArn)
	live, err := p.livePolicyEntities(ctx, state.PolicyArn)
	if err != nil {
		return nil, fmt.Errorf("failed to list policy attachments: %w", err)
	}
	kinds := []struct {
		kind          string
		live, desired []string
		attach        func(name string) error
		detach        func(name string) error
	}{
		{"user", live.Users, desired.Users,
			func(n string) error {
				_, err := p.iamClient.AttachUserPolicy(ctx, &iam.AttachUserPolicyInput{UserName: aws.String(n), PolicyArn: arn})
				return err
			},
			func(n string) error {
				_, err := p.iamClient.DetachUserPolicy(ctx, &iam.DetachUserPolicyInput{UserName: aws.String(n), PolicyArn: arn})
				return err
			}},
		{"role", live.Roles, desired.Roles,
			func(n string) error {
				_, err := p.iamClient.AttachRolePolicy(ctx, &iam.AttachRolePolicyInput{RoleName: aws.String(n), PolicyArn: arn})
				return err
			},
			func(n string) error {
				_, err := p.iamClient.DetachRolePolicy(ctx, &iam.DetachRolePolicyInput{RoleName: aws.String(n), PolicyArn: arn})
				return err
			}},
		{"group", live.Groups, desired.Groups,
			func(n string) error {
				_, err := p.iamClient.AttachGroupPolicy(ctx, &iam.AttachGroupPolicyInput{GroupName: aws.String(n), PolicyArn: arn})
				return err
			},
			func(n string) error {
				_, err := p.iamClient.DetachGroupPolicy(ctx, &iam.DetachGroupPolicyInput{GroupName: aws.String(n), PolicyArn: arn})
				return err
			}},
	}
	for _, k := range kinds {
		add, remove := setChanges(k.live, k.desired)
		for _, n := range add {
			if err := k.attach(n); err != nil {
				return nil, fmt.Errorf("failed to attach policy to %s %s: %w", k.kind, n, err)
			}
		}
		for _, n := range remove {
			if err := k.detach(n); err != nil {
				return nil, fmt.Errorf("failed to detach policy from %s %s: %w", k.kind, n, err)
			}
		}
	}
	state.Users, state.Roles, state.Groups = desired.Users, desired.Roles, desired.Groups
	stateJSON, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	return &pb.ApplyResponse{NewStateJson: stateJSON}, nil
}

// readPolicyAttachmentInputs reads the members a policy is attached to.
// Each list is compared with the applied members recorded in state (the
// configuration usually references them), and reported live when it
// differs.
func readPolicyAttachmentInputs(p *Provider, ctx context.Context, arn string, state, inputs map[string]any) (map[string]any, error) {
	live, err := p.livePolicyEntities(ctx, arn)
	if err != nil {
		if ok, ferr := found(err); !ok && ferr == nil {
			return nil, nil
		}
		return nil, err
	}
	var applied PolicyAttachmentState
	if err := remarshal(state, &applied); err != nil {
		return nil, err
	}
	out := map[string]any{}
	for _, k := range []struct {
		key           string
		live, applied []string
	}{{"users", live.Users, applied.Users}, {"roles", live.Roles, applied.Roles}, {"groups", live.Groups, applied.Groups}} {
		if !sameStringSet(k.live, k.applied) {
			out[k.key] = liveList(k.live, nil)
		}
	}
	return out, nil
}
