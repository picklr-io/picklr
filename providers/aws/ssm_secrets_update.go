package aws

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	ssmtypes "github.com/aws/aws-sdk-go-v2/service/ssm/types"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

// updateSSMParameter overwrites a parameter's value and settings. Its tags
// are changed by the parameter's tagger (see withTags).
func (p *Provider) updateSSMParameter(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired SSMParameterConfig
	var state SSMParameterState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	input := &ssm.PutParameterInput{
		Name:      &desired.ParameterName,
		Value:     &desired.Value,
		Type:      ssmtypes.ParameterType(desired.ParameterType),
		Tier:      ssmtypes.ParameterTier(desired.Tier),
		Overwrite: aws.Bool(true),
	}
	if desired.Description != "" || prior.Description != "" {
		input.Description = &desired.Description
	}
	if desired.KeyId != "" {
		input.KeyId = &desired.KeyId
	}
	if desired.DataType != "" {
		input.DataType = &desired.DataType
	}
	out, err := p.ssmClient.PutParameter(ctx, input)
	if err != nil {
		return nil, fmt.Errorf("failed to update SSM parameter: %w", err)
	}
	state.Version = out.Version
	stateJSON, _ := json.Marshal(state)
	return &pb.ApplyResponse{NewStateJson: stateJSON}, nil
}

// readSSMParameterInputs reads a parameter's live value, type, tier and
// description.
func readSSMParameterInputs(p *Provider, ctx context.Context, name string, _, inputs map[string]any) (map[string]any, error) {
	got, err := p.ssmClient.GetParameter(ctx, &ssm.GetParameterInput{Name: &name, WithDecryption: aws.Bool(true)})
	if err != nil {
		if ok, ferr := found(err); !ok && ferr == nil {
			return nil, nil // gone; the existence check reports it
		}
		return nil, err
	}
	live := map[string]any{"parameter_type": string(got.Parameter.Type)}
	if !hasReference(inputs["value"]) {
		live["value"] = aws.ToString(got.Parameter.Value)
	}
	desc, err := p.ssmClient.DescribeParameters(ctx, &ssm.DescribeParametersInput{
		ParameterFilters: []ssmtypes.ParameterStringFilter{{Key: aws.String("Name"), Values: []string{name}}},
	})
	if err != nil {
		return nil, err
	}
	if len(desc.Parameters) > 0 {
		meta := desc.Parameters[0]
		if meta.Tier != "" {
			live["tier"] = string(meta.Tier)
		}
		if inputs["description"] != nil {
			live["description"] = aws.ToString(meta.Description)
		}
	}
	return live, nil
}

// updateSecret changes a secret's description and KMS key.
func (p *Provider) updateSecret(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired SecretConfig
	var state SecretState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	input := &secretsmanager.UpdateSecretInput{SecretId: &state.ARN}
	if desired.Description != prior.Description {
		input.Description = &desired.Description
	}
	if desired.KmsKeyID != prior.KmsKeyID && desired.KmsKeyID != "" {
		input.KmsKeyId = &desired.KmsKeyID
	}
	if _, err := p.secretsmanagerClient.UpdateSecret(ctx, input); err != nil {
		return nil, fmt.Errorf("failed to update secret: %w", err)
	}
	return unchanged(req)
}

// readSecretInputs reads the secret settings the configuration sets.
func readSecretInputs(p *Provider, ctx context.Context, arn string, _, inputs map[string]any) (map[string]any, error) {
	out, err := p.secretsmanagerClient.DescribeSecret(ctx, &secretsmanager.DescribeSecretInput{SecretId: &arn})
	if err != nil {
		return nil, err
	}
	live := map[string]any{}
	if inputs["description"] != nil {
		live["description"] = aws.ToString(out.Description)
	}
	if inputs["kms_key_id"] != nil && !hasReference(inputs["kms_key_id"]) && out.KmsKeyId != nil {
		live["kms_key_id"] = aws.ToString(out.KmsKeyId)
	}
	return live, nil
}
