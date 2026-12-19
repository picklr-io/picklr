package aws

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	dynamodbtypes "github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	iamtypes "github.com/aws/aws-sdk-go-v2/service/iam/types"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	lambdatypes "github.com/aws/aws-sdk-go-v2/service/lambda/types"
	"github.com/aws/aws-sdk-go-v2/service/rds"
	"github.com/aws/aws-sdk-go-v2/service/sns"
	snstypes "github.com/aws/aws-sdk-go-v2/service/sns/types"
	"github.com/aws/aws-sdk-go-v2/service/sqs"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
	"github.com/picklr-io/picklr/providers/internal/changes"
)

// inPlaceUpdater changes a resource without replacing it. It only runs when
// every changed attribute is in attrs; any other change replaces the resource.
type inPlaceUpdater struct {
	attrs  map[string]bool
	update func(p *Provider, ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error)
}

func attrSet(names ...string) map[string]bool {
	m := make(map[string]bool, len(names))
	for _, n := range names {
		m[n] = true
	}
	return m
}

var inPlaceUpdaters = map[string]inPlaceUpdater{
	"aws:SNS.Topic": {
		attrs:  attrSet("display_name", "kms_master_key_id", "tags"),
		update: (*Provider).updateTopic,
	},
	"aws:SQS.Queue": {
		attrs: attrSet("visibility_timeout", "message_retention_period", "delay_seconds",
			"receive_message_wait_time_seconds", "redrive_policy", "content_based_deduplication", "tags"),
		update: (*Provider).updateQueue,
	},
	"aws:IAM.Role": {
		attrs:  attrSet("assume_role_policy", "tags"),
		update: (*Provider).updateRole,
	},
	"aws:Lambda.Function": {
		attrs:  attrSet("runtime", "handler", "role", "code", "code_sha256"),
		update: (*Provider).updateFunction,
	},
	"aws:DynamoDB.Table": {
		attrs:  attrSet("billing_mode"),
		update: (*Provider).updateTable,
	},
	"aws:CloudWatch.LogGroup": {
		attrs:  attrSet("retention_in_days"),
		update: (*Provider).updateLogGroup,
	},
	"aws:RDS.Instance": {
		attrs:  attrSet("instance_class", "allocated_storage", "master_user_password"),
		update: (*Provider).updateDBInstance,
	},
}

// planByAttributes is the plan for resources without dedicated plan logic: an
// update when every changed attribute can change in place, otherwise a
// replacement that names the attributes forcing it.
func planByAttributes(req *pb.PlanRequest) (*pb.PlanResponse, error) {
	if len(req.PriorInputsJson) == 0 {
		// No record of what was applied: the safe choice is to recreate.
		return &pb.PlanResponse{Action: pb.PlanResponse_REPLACE}, nil
	}
	changed, err := changes.Keys(req.PriorInputsJson, req.DesiredConfigJson)
	if err != nil {
		return nil, err
	}
	if len(changed) == 0 {
		return &pb.PlanResponse{Action: pb.PlanResponse_NOOP}, nil
	}
	forced := changed
	if u, ok := inPlaceUpdaters[req.Type]; ok {
		forced = changes.Outside(changed, u.attrs)
	}
	if len(forced) == 0 {
		return &pb.PlanResponse{Action: pb.PlanResponse_UPDATE, ChangedAttributes: changed}, nil
	}
	return &pb.PlanResponse{
		Action:            pb.PlanResponse_REPLACE,
		ChangedAttributes: changed,
		RequiresReplace:   forced,
	}, nil
}

// decodeUpdate unmarshals the prior inputs, the desired config and the prior
// state of an update request.
func decodeUpdate(req *pb.ApplyRequest, prior, desired, state any) error {
	if len(req.PriorInputsJson) > 0 {
		if err := json.Unmarshal(req.PriorInputsJson, prior); err != nil {
			return fmt.Errorf("failed to unmarshal prior inputs: %w", err)
		}
	}
	if err := decodeDesired(req.DesiredConfigJson, desired); err != nil {
		return fmt.Errorf("failed to unmarshal desired: %w", err)
	}
	if err := json.Unmarshal(req.PriorStateJson, state); err != nil {
		return fmt.Errorf("failed to unmarshal prior state: %w", err)
	}
	return nil
}

// tagChanges returns the tags to set and the keys to remove.
func tagChanges(prior, desired map[string]string) (map[string]string, []string) {
	set := map[string]string{}
	for k, v := range desired {
		if old, ok := prior[k]; !ok || old != v {
			set[k] = v
		}
	}
	var remove []string
	for k := range prior {
		if _, ok := desired[k]; !ok {
			remove = append(remove, k)
		}
	}
	sort.Strings(remove)
	return set, remove
}

// unchanged returns the prior state as the new state; in-place updates keep
// identifiers.
func unchanged(req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	return &pb.ApplyResponse{NewStateJson: req.PriorStateJson}, nil
}

func (p *Provider) updateTopic(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired TopicConfig
	var state TopicState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	setAttr := func(name, value string) error {
		_, err := p.snsClient.SetTopicAttributes(ctx, &sns.SetTopicAttributesInput{
			TopicArn: &state.ARN, AttributeName: aws.String(name), AttributeValue: aws.String(value),
		})
		if err != nil {
			return fmt.Errorf("failed to set topic %s: %w", name, err)
		}
		return nil
	}
	if prior.DisplayName != desired.DisplayName {
		if err := setAttr("DisplayName", desired.DisplayName); err != nil {
			return nil, err
		}
	}
	if prior.KmsMasterKeyId != desired.KmsMasterKeyId {
		if err := setAttr("KmsMasterKeyId", desired.KmsMasterKeyId); err != nil {
			return nil, err
		}
	}
	set, remove := tagChanges(prior.Tags, desired.Tags)
	if len(set) > 0 {
		var tags []snstypes.Tag
		for k, v := range set {
			tags = append(tags, snstypes.Tag{Key: aws.String(k), Value: aws.String(v)})
		}
		if _, err := p.snsClient.TagResource(ctx, &sns.TagResourceInput{ResourceArn: &state.ARN, Tags: tags}); err != nil {
			return nil, fmt.Errorf("failed to tag topic: %w", err)
		}
	}
	if len(remove) > 0 {
		if _, err := p.snsClient.UntagResource(ctx, &sns.UntagResourceInput{ResourceArn: &state.ARN, TagKeys: remove}); err != nil {
			return nil, fmt.Errorf("failed to untag topic: %w", err)
		}
	}
	return unchanged(req)
}

func (p *Provider) updateQueue(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired QueueConfig
	var state QueueState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	attrs := map[string]string{
		"VisibilityTimeout":             fmt.Sprintf("%d", desired.VisibilityTimeout),
		"MessageRetentionPeriod":        fmt.Sprintf("%d", desired.MessageRetentionPeriod),
		"DelaySeconds":                  fmt.Sprintf("%d", desired.DelaySeconds),
		"ReceiveMessageWaitTimeSeconds": fmt.Sprintf("%d", desired.ReceiveMessageWaitTimeSeconds),
		"RedrivePolicy":                 desired.RedrivePolicy,
	}
	if desired.FifoQueue {
		attrs["ContentBasedDeduplication"] = fmt.Sprintf("%t", desired.ContentBasedDeduplication)
	}
	if _, err := p.sqsClient.SetQueueAttributes(ctx, &sqs.SetQueueAttributesInput{QueueUrl: &state.URL, Attributes: attrs}); err != nil {
		return nil, fmt.Errorf("failed to update queue attributes: %w", err)
	}
	set, remove := tagChanges(prior.Tags, desired.Tags)
	if len(set) > 0 {
		if _, err := p.sqsClient.TagQueue(ctx, &sqs.TagQueueInput{QueueUrl: &state.URL, Tags: set}); err != nil {
			return nil, fmt.Errorf("failed to tag queue: %w", err)
		}
	}
	if len(remove) > 0 {
		if _, err := p.sqsClient.UntagQueue(ctx, &sqs.UntagQueueInput{QueueUrl: &state.URL, TagKeys: remove}); err != nil {
			return nil, fmt.Errorf("failed to untag queue: %w", err)
		}
	}
	return unchanged(req)
}

func (p *Provider) updateRole(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired RoleConfig
	var state RoleState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	if prior.AssumeRolePolicy != desired.AssumeRolePolicy {
		if _, err := p.iamClient.UpdateAssumeRolePolicy(ctx, &iam.UpdateAssumeRolePolicyInput{
			RoleName: &state.Name, PolicyDocument: &desired.AssumeRolePolicy,
		}); err != nil {
			return nil, fmt.Errorf("failed to update assume role policy: %w", err)
		}
	}
	set, remove := tagChanges(prior.Tags, desired.Tags)
	if len(set) > 0 {
		var tags []iamtypes.Tag
		for k, v := range set {
			tags = append(tags, iamtypes.Tag{Key: aws.String(k), Value: aws.String(v)})
		}
		if _, err := p.iamClient.TagRole(ctx, &iam.TagRoleInput{RoleName: &state.Name, Tags: tags}); err != nil {
			return nil, fmt.Errorf("failed to tag role: %w", err)
		}
	}
	if len(remove) > 0 {
		if _, err := p.iamClient.UntagRole(ctx, &iam.UntagRoleInput{RoleName: &state.Name, TagKeys: remove}); err != nil {
			return nil, fmt.Errorf("failed to untag role: %w", err)
		}
	}
	return unchanged(req)
}

func (p *Provider) updateFunction(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired FunctionConfig
	var state FunctionState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	if prior.Runtime != desired.Runtime || prior.Handler != desired.Handler || prior.Role != desired.Role {
		if _, err := p.lambdaClient.UpdateFunctionConfiguration(ctx, &lambda.UpdateFunctionConfigurationInput{
			FunctionName: &state.Name,
			Runtime:      lambdatypes.Runtime(desired.Runtime),
			Handler:      &desired.Handler,
			Role:         &desired.Role,
		}); err != nil {
			return nil, fmt.Errorf("failed to update function configuration: %w", err)
		}
		// Configuration and code updates can't overlap.
		if err := lambda.NewFunctionUpdatedV2Waiter(p.lambdaClient).Wait(ctx,
			&lambda.GetFunctionInput{FunctionName: &state.Name}, 5*time.Minute); err != nil {
			return nil, fmt.Errorf("waiting for function configuration update: %w", err)
		}
	}
	if prior.Code != desired.Code || prior.CodeSHA256 != desired.CodeSHA256 {
		zip, err := readCode(desired.Code)
		if err != nil {
			return nil, fmt.Errorf("failed to read code file: %w", err)
		}
		if _, err := p.lambdaClient.UpdateFunctionCode(ctx, &lambda.UpdateFunctionCodeInput{
			FunctionName: &state.Name,
			ZipFile:      zip,
		}); err != nil {
			return nil, fmt.Errorf("failed to update function code: %w", err)
		}
	}
	return unchanged(req)
}

func (p *Provider) updateTable(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired TableConfig
	var state TableState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	if _, err := p.dynamodbClient.UpdateTable(ctx, &dynamodb.UpdateTableInput{
		TableName:   &state.Name,
		BillingMode: dynamodbtypes.BillingMode(desired.BillingMode),
	}); err != nil {
		return nil, fmt.Errorf("failed to update table: %w", err)
	}
	return unchanged(req)
}

func (p *Provider) updateLogGroup(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired LogGroupConfig
	var state LogGroupState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	var err error
	if desired.RetentionInDays > 0 {
		_, err = p.cloudwatchlogsClient.PutRetentionPolicy(ctx, &cloudwatchlogs.PutRetentionPolicyInput{
			LogGroupName:    &state.LogGroupName,
			RetentionInDays: aws.Int32(int32(desired.RetentionInDays)),
		})
	} else {
		_, err = p.cloudwatchlogsClient.DeleteRetentionPolicy(ctx, &cloudwatchlogs.DeleteRetentionPolicyInput{
			LogGroupName: &state.LogGroupName,
		})
	}
	if err != nil {
		return nil, fmt.Errorf("failed to update log group retention: %w", err)
	}
	return unchanged(req)
}

func (p *Provider) updateDBInstance(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired DBInstanceConfig
	var state DBInstanceState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	input := &rds.ModifyDBInstanceInput{
		DBInstanceIdentifier: &state.Identifier,
		ApplyImmediately:     aws.Bool(true),
	}
	if prior.InstanceClass != desired.InstanceClass {
		input.DBInstanceClass = &desired.InstanceClass
	}
	if prior.AllocatedStorage != desired.AllocatedStorage {
		input.AllocatedStorage = aws.Int32(int32(desired.AllocatedStorage))
	}
	if prior.MasterUserPassword != desired.MasterUserPassword {
		input.MasterUserPassword = &desired.MasterUserPassword
	}
	if _, err := p.rdsClient.ModifyDBInstance(ctx, input); err != nil {
		return nil, fmt.Errorf("failed to modify DB instance: %w", err)
	}
	return unchanged(req)
}
