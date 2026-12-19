package aws

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

type TableConfig struct {
	TableName           string                `json:"table_name"`
	Attributes          []AttributeDefinition `json:"attributes"`
	KeySchema           []KeySchemaElement    `json:"key_schema"`
	BillingMode         string                `json:"billing_mode"`
	ReadCapacity        *int64                `json:"read_capacity"`
	WriteCapacity       *int64                `json:"write_capacity"`
	TTLAttribute        *string               `json:"ttl_attribute"`
	PointInTimeRecovery *bool                 `json:"point_in_time_recovery"`
	DeletionProtection  *bool                 `json:"deletion_protection"`
	Tags                map[string]string     `json:"tags"`
}

type AttributeDefinition struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

type KeySchemaElement struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

type TableState struct {
	Name string `json:"name"`
	ARN  string `json:"arn"`
}

func (p *Provider) applyTable(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	if req.DesiredConfigJson == nil {
		var prior TableState
		if err := json.Unmarshal(req.PriorStateJson, &prior); err != nil {
			return nil, fmt.Errorf("failed to unmarshal prior state: %w", err)
		}
		if prior.Name != "" {
			_, err := p.dynamodbClient.DeleteTable(ctx, &dynamodb.DeleteTableInput{
				TableName: &prior.Name,
			})
			if err != nil {
				return nil, fmt.Errorf("failed to delete table: %w", err)
			}
		}
		return &pb.ApplyResponse{}, nil
	}

	var desired TableConfig
	if err := decodeDesired(req.DesiredConfigJson, &desired); err != nil {
		return nil, fmt.Errorf("failed to unmarshal desired: %w", err)
	}

	var attrs []types.AttributeDefinition
	for _, a := range desired.Attributes {
		attrs = append(attrs, types.AttributeDefinition{
			AttributeName: &a.Name,
			AttributeType: types.ScalarAttributeType(a.Type),
		})
	}

	var keySchema []types.KeySchemaElement
	for _, k := range desired.KeySchema {
		keySchema = append(keySchema, types.KeySchemaElement{
			AttributeName: &k.Name,
			KeyType:       types.KeyType(k.Type),
		})
	}

	in := &dynamodb.CreateTableInput{
		TableName:                 &desired.TableName,
		AttributeDefinitions:      attrs,
		KeySchema:                 keySchema,
		BillingMode:               types.BillingMode(desired.BillingMode),
		ProvisionedThroughput:     tableThroughput(desired),
		DeletionProtectionEnabled: desired.DeletionProtection,
	}
	for _, k := range sortedTagKeys(desired.Tags) {
		in.Tags = append(in.Tags, types.Tag{Key: aws.String(k), Value: aws.String(desired.Tags[k])})
	}
	resp, err := p.dynamodbClient.CreateTable(ctx, in)
	if err != nil {
		return nil, fmt.Errorf("failed to create table: %w", err)
	}
	if desired.TTLAttribute != nil || aws.ToBool(desired.PointInTimeRecovery) {
		// TTL and backups can only be set once the table is active.
		if err := dynamodb.NewTableExistsWaiter(p.dynamodbClient).Wait(ctx,
			&dynamodb.DescribeTableInput{TableName: &desired.TableName}, 10*time.Minute); err != nil {
			return nil, fmt.Errorf("waiting for table %s: %w", desired.TableName, err)
		}
		if err := p.setTableTTL(ctx, desired.TableName, nil, desired.TTLAttribute); err != nil {
			return nil, err
		}
		if err := p.setTableBackups(ctx, desired.TableName, desired.PointInTimeRecovery); err != nil {
			return nil, err
		}
	}

	newState := TableState{
		Name: *resp.TableDescription.TableName,
		ARN:  *resp.TableDescription.TableArn,
	}
	stateJSON, _ := json.Marshal(newState)

	return &pb.ApplyResponse{NewStateJson: stateJSON}, nil
}

// tableThroughput is the provisioned throughput for a PROVISIONED table.
func tableThroughput(c TableConfig) *types.ProvisionedThroughput {
	if c.BillingMode != string(types.BillingModeProvisioned) {
		return nil
	}
	return &types.ProvisionedThroughput{
		ReadCapacityUnits:  aws.Int64(aws.ToInt64(c.ReadCapacity)),
		WriteCapacityUnits: aws.Int64(aws.ToInt64(c.WriteCapacity)),
	}
}

// setTableTTL moves a table's TTL from the prior attribute to the desired one.
func (p *Provider) setTableTTL(ctx context.Context, table string, prior, desired *string) error {
	if aws.ToString(prior) == aws.ToString(desired) {
		return nil
	}
	if prior != nil {
		if _, err := p.dynamodbClient.UpdateTimeToLive(ctx, &dynamodb.UpdateTimeToLiveInput{TableName: &table,
			TimeToLiveSpecification: &types.TimeToLiveSpecification{AttributeName: prior, Enabled: aws.Bool(false)}}); err != nil {
			return fmt.Errorf("failed to disable TTL on %s: %w", table, err)
		}
	}
	if desired != nil {
		if _, err := p.dynamodbClient.UpdateTimeToLive(ctx, &dynamodb.UpdateTimeToLiveInput{TableName: &table,
			TimeToLiveSpecification: &types.TimeToLiveSpecification{AttributeName: desired, Enabled: aws.Bool(true)}}); err != nil {
			return fmt.Errorf("failed to enable TTL on %s: %w", table, err)
		}
	}
	return nil
}

// setTableBackups turns point-in-time recovery on or off.
func (p *Provider) setTableBackups(ctx context.Context, table string, enabled *bool) error {
	if _, err := p.dynamodbClient.UpdateContinuousBackups(ctx, &dynamodb.UpdateContinuousBackupsInput{TableName: &table,
		PointInTimeRecoverySpecification: &types.PointInTimeRecoverySpecification{PointInTimeRecoveryEnabled: aws.Bool(aws.ToBool(enabled))}}); err != nil {
		return fmt.Errorf("failed to set point-in-time recovery on %s: %w", table, err)
	}
	return nil
}
