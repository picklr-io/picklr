package aws

import (
	"context"
	"fmt"
	"net/url"
	"sort"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	iamtypes "github.com/aws/aws-sdk-go-v2/service/iam/types"
	"github.com/aws/aws-sdk-go-v2/service/kms"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

// maxPolicyVersions is how many versions IAM keeps for a managed policy.
const maxPolicyVersions = 5

// updatePolicy publishes the new document as the policy's default version,
// so every role, user and group it is attached to keeps it. At the version
// limit the oldest non-default version is deleted first.
func (p *Provider) updatePolicy(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired PolicyConfig
	var state PolicyState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	versions, err := p.nonDefaultPolicyVersions(ctx, state.ARN)
	if err != nil {
		return nil, err
	}
	if len(versions)+1 >= maxPolicyVersions {
		if err := p.deletePolicyVersion(ctx, state.ARN, versions[0]); err != nil {
			return nil, err
		}
	}
	_, err = p.iamClient.CreatePolicyVersion(ctx, &iam.CreatePolicyVersionInput{
		PolicyArn: &state.ARN, PolicyDocument: &desired.Policy, SetAsDefault: true,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to publish policy version: %w", err)
	}
	return unchanged(req)
}

// nonDefaultPolicyVersions lists a policy's non-default versions, oldest
// first.
func (p *Provider) nonDefaultPolicyVersions(ctx context.Context, arn string) ([]iamtypes.PolicyVersion, error) {
	out, err := p.iamClient.ListPolicyVersions(ctx, &iam.ListPolicyVersionsInput{PolicyArn: &arn})
	if err != nil {
		return nil, fmt.Errorf("failed to list policy versions: %w", err)
	}
	var versions []iamtypes.PolicyVersion
	for _, v := range out.Versions {
		if !v.IsDefaultVersion {
			versions = append(versions, v)
		}
	}
	sort.Slice(versions, func(i, j int) bool {
		return aws.ToTime(versions[i].CreateDate).Before(aws.ToTime(versions[j].CreateDate))
	})
	return versions, nil
}

func (p *Provider) deletePolicyVersion(ctx context.Context, arn string, v iamtypes.PolicyVersion) error {
	_, err := p.iamClient.DeletePolicyVersion(ctx, &iam.DeletePolicyVersionInput{PolicyArn: &arn, VersionId: v.VersionId})
	if err != nil {
		return fmt.Errorf("failed to delete policy version %s: %w", aws.ToString(v.VersionId), err)
	}
	return nil
}

// readPolicyInputs reads the document of a policy's default version.
func readPolicyInputs(p *Provider, ctx context.Context, arn string, _, inputs map[string]any) (map[string]any, error) {
	if hasReference(inputs["policy"]) {
		return nil, nil
	}
	pol, err := p.iamClient.GetPolicy(ctx, &iam.GetPolicyInput{PolicyArn: &arn})
	if err != nil {
		return nil, err
	}
	ver, err := p.iamClient.GetPolicyVersion(ctx, &iam.GetPolicyVersionInput{PolicyArn: &arn, VersionId: pol.Policy.DefaultVersionId})
	if err != nil {
		return nil, err
	}
	doc, err := url.QueryUnescape(aws.ToString(ver.PolicyVersion.Document))
	if err != nil {
		return nil, fmt.Errorf("failed to decode policy document: %w", err)
	}
	if recorded, _ := inputs["policy"].(string); sameJSON(recorded, doc) {
		return nil, nil
	}
	return map[string]any{"policy": doc}, nil
}

// updateKey changes a KMS key's description, policy, enabled state and
// rotation. A replaced key would orphan everything encrypted with it.
func (p *Provider) updateKey(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired KeyConfig
	var state KeyState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	id := &state.KeyID
	if desired.Description != prior.Description {
		if _, err := p.kmsClient.UpdateKeyDescription(ctx, &kms.UpdateKeyDescriptionInput{KeyId: id, Description: &desired.Description}); err != nil {
			return nil, fmt.Errorf("failed to update key description: %w", err)
		}
	}
	if desired.Policy != prior.Policy && desired.Policy != "" {
		if _, err := p.kmsClient.PutKeyPolicy(ctx, &kms.PutKeyPolicyInput{KeyId: id, PolicyName: aws.String("default"), Policy: &desired.Policy}); err != nil {
			return nil, fmt.Errorf("failed to update key policy: %w", err)
		}
	}
	// KMS only changes rotation on an enabled key: enable first, disable last.
	if desired.Enabled && !prior.Enabled {
		if _, err := p.kmsClient.EnableKey(ctx, &kms.EnableKeyInput{KeyId: id}); err != nil {
			return nil, fmt.Errorf("failed to enable key: %w", err)
		}
	}
	if desired.Rotation != nil && (prior.Rotation == nil || *prior.Rotation != *desired.Rotation) {
		if err := p.setKeyRotation(ctx, state.KeyID, *desired.Rotation); err != nil {
			return nil, err
		}
	}
	if !desired.Enabled && prior.Enabled {
		if _, err := p.kmsClient.DisableKey(ctx, &kms.DisableKeyInput{KeyId: id}); err != nil {
			return nil, fmt.Errorf("failed to disable key: %w", err)
		}
	}
	return unchanged(req)
}

func (p *Provider) setKeyRotation(ctx context.Context, id string, on bool) error {
	var err error
	if on {
		_, err = p.kmsClient.EnableKeyRotation(ctx, &kms.EnableKeyRotationInput{KeyId: &id})
	} else {
		_, err = p.kmsClient.DisableKeyRotation(ctx, &kms.DisableKeyRotationInput{KeyId: &id})
	}
	if err != nil {
		return fmt.Errorf("failed to set key rotation: %w", err)
	}
	return nil
}

// readKeyInputs reads a key's description and enabled state, and its policy
// and rotation when configured.
func readKeyInputs(p *Provider, ctx context.Context, id string, _, inputs map[string]any) (map[string]any, error) {
	out, err := p.kmsClient.DescribeKey(ctx, &kms.DescribeKeyInput{KeyId: &id})
	if err != nil {
		return nil, err
	}
	live := map[string]any{"enabled": out.KeyMetadata.Enabled}
	if inputs["description"] != nil {
		live["description"] = aws.ToString(out.KeyMetadata.Description)
	}
	if recorded, ok := inputs["policy"].(string); ok && recorded != "" && !hasReference(recorded) {
		pol, err := p.kmsClient.GetKeyPolicy(ctx, &kms.GetKeyPolicyInput{KeyId: &id, PolicyName: aws.String("default")})
		if err != nil {
			return nil, err
		}
		if doc := aws.ToString(pol.Policy); !sameJSON(recorded, doc) {
			live["policy"] = doc
		}
	}
	if inputs["enable_key_rotation"] != nil {
		rot, err := p.kmsClient.GetKeyRotationStatus(ctx, &kms.GetKeyRotationStatusInput{KeyId: &id})
		if err != nil {
			return nil, err
		}
		live["enable_key_rotation"] = rot.KeyRotationEnabled
	}
	return live, nil
}
