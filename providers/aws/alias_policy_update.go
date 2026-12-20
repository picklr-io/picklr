package aws

import (
	"context"
	"fmt"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/kms"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

// updateAlias points a KMS alias at a different key with UpdateAlias, so
// code that encrypts with the alias uses the new key from then on. Data
// encrypted under the old key still decrypts with it.
func (p *Provider) updateAlias(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired AliasConfig
	var state AliasState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	if _, err := p.kmsClient.UpdateAlias(ctx, &kms.UpdateAliasInput{
		AliasName:   aws.String(state.AliasName),
		TargetKeyId: aws.String(desired.TargetKeyID),
	}); err != nil {
		return nil, fmt.Errorf("failed to update alias: %w", err)
	}
	state.TargetKeyID = desired.TargetKeyID
	return marshalNewState(state)
}

// readAliasInputs reads the key an alias points at. KMS reports a key ID, so
// a key ARN that ends with that ID is the same key. A target given as a
// reference is compared with the key applied last, recorded in state.
func readAliasInputs(p *Provider, ctx context.Context, name string, state, inputs map[string]any) (map[string]any, error) {
	recorded, _ := inputs["target_key_id"].(string)
	applied := recorded
	if hasReference(recorded) {
		applied, _ = state["target_key_id"].(string)
	}
	if applied == "" {
		return nil, nil
	}
	in := &kms.ListAliasesInput{}
	for {
		out, err := p.kmsClient.ListAliases(ctx, in)
		if err != nil {
			return nil, err
		}
		for _, a := range out.Aliases {
			if aws.ToString(a.AliasName) != name {
				continue
			}
			live := aws.ToString(a.TargetKeyId)
			if live == applied || strings.HasSuffix(applied, "/"+live) {
				return map[string]any{"target_key_id": recorded}, nil
			}
			return map[string]any{"target_key_id": live}, nil
		}
		if !out.Truncated || out.NextMarker == nil {
			return nil, nil
		}
		in.Marker = out.NextMarker
	}
}

// readSecretPolicyInputs reads a secret's live resource policy, keeping the
// recorded text when it is the same document.
func readSecretPolicyInputs(p *Provider, ctx context.Context, id string, _, inputs map[string]any) (map[string]any, error) {
	recorded, _ := inputs["resource_policy"].(string)
	if hasReference(recorded) {
		return nil, nil
	}
	out, err := p.secretsmanagerClient.GetResourcePolicy(ctx, &secretsmanager.GetResourcePolicyInput{SecretId: &id})
	if err != nil {
		if ok, ferr := found(err); !ok && ferr == nil {
			return nil, nil
		}
		return nil, err
	}
	live := aws.ToString(out.ResourcePolicy)
	if sameJSON(live, recorded) {
		live = recorded
	}
	return map[string]any{"resource_policy": live}, nil
}
