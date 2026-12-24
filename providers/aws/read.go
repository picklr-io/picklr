package aws

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/ecr"
	"github.com/aws/aws-sdk-go-v2/service/ecs"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	"github.com/aws/aws-sdk-go-v2/service/kms"
	kmstypes "github.com/aws/aws-sdk-go-v2/service/kms/types"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/rds"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"
	"github.com/aws/aws-sdk-go-v2/service/sns"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	"github.com/aws/smithy-go"
	smithyhttp "github.com/aws/smithy-go/transport/http"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

// existsFunc reports whether the resource recorded in state still exists.
// key is the value of the state attribute named in its existenceCheck.
type existsFunc func(p *Provider, ctx context.Context, key string) (bool, error)

type existenceCheck struct {
	key    string // state attribute identifying the resource
	exists existsFunc
}

// lookupCheck is an existence check for a resource identified by more than one
// state attribute. key must be non-empty for the check to run.
type lookupCheck struct {
	key    string
	lookup func(p *Provider, ctx context.Context, s stateAttrs) (bool, error)
}

// lookupChecks holds the lookupCheck for each type that needs one; a type
// is in this map or in existenceChecks, not both.
var lookupChecks = map[string]lookupCheck{}

// stateAttrs is a resource's recorded state.
type stateAttrs map[string]any

// get returns a string attribute, or "" when it is missing.
func (s stateAttrs) get(key string) string {
	v, _ := s[key].(string)
	return v
}

// existenceChecks covers the resources whose disappearance `refresh` detects.
// Other types report the recorded state unchanged.
var existenceChecks = map[string]existenceCheck{
	"aws:S3.Bucket": {"name", func(p *Provider, ctx context.Context, name string) (bool, error) {
		_, err := p.s3Client.HeadBucket(ctx, &s3.HeadBucketInput{Bucket: &name})
		return found(err)
	}},
	"aws:EC2.Vpc": {"id", func(p *Provider, ctx context.Context, id string) (bool, error) {
		out, err := p.ec2Client.DescribeVpcs(ctx, &ec2.DescribeVpcsInput{VpcIds: []string{id}})
		if ok, err := found(err); !ok || err != nil {
			return ok, err
		}
		return len(out.Vpcs) > 0, nil
	}},
	"aws:EC2.Subnet": {"id", func(p *Provider, ctx context.Context, id string) (bool, error) {
		out, err := p.ec2Client.DescribeSubnets(ctx, &ec2.DescribeSubnetsInput{SubnetIds: []string{id}})
		if ok, err := found(err); !ok || err != nil {
			return ok, err
		}
		return len(out.Subnets) > 0, nil
	}},
	"aws:EC2.SecurityGroup": {"id", func(p *Provider, ctx context.Context, id string) (bool, error) {
		out, err := p.ec2Client.DescribeSecurityGroups(ctx, &ec2.DescribeSecurityGroupsInput{GroupIds: []string{id}})
		if ok, err := found(err); !ok || err != nil {
			return ok, err
		}
		return len(out.SecurityGroups) > 0, nil
	}},
	"aws:EC2.InternetGateway": {"id", func(p *Provider, ctx context.Context, id string) (bool, error) {
		out, err := p.ec2Client.DescribeInternetGateways(ctx, &ec2.DescribeInternetGatewaysInput{InternetGatewayIds: []string{id}})
		if ok, err := found(err); !ok || err != nil {
			return ok, err
		}
		return len(out.InternetGateways) > 0, nil
	}},
	"aws:EC2.RouteTable": {"id", func(p *Provider, ctx context.Context, id string) (bool, error) {
		out, err := p.ec2Client.DescribeRouteTables(ctx, &ec2.DescribeRouteTablesInput{RouteTableIds: []string{id}})
		if ok, err := found(err); !ok || err != nil {
			return ok, err
		}
		return len(out.RouteTables) > 0, nil
	}},
	"aws:EC2.Instance": {"id", func(p *Provider, ctx context.Context, id string) (bool, error) {
		out, err := p.ec2Client.DescribeInstances(ctx, &ec2.DescribeInstancesInput{InstanceIds: []string{id}})
		if ok, err := found(err); !ok || err != nil {
			return ok, err
		}
		for _, r := range out.Reservations {
			for _, inst := range r.Instances {
				if inst.State != nil && inst.State.Name != ec2types.InstanceStateNameTerminated &&
					inst.State.Name != ec2types.InstanceStateNameShuttingDown {
					return true, nil
				}
			}
		}
		return false, nil
	}},
	"aws:IAM.Role": {"name", func(p *Provider, ctx context.Context, name string) (bool, error) {
		_, err := p.iamClient.GetRole(ctx, &iam.GetRoleInput{RoleName: &name})
		return found(err)
	}},
	"aws:SQS.Queue": {"url", func(p *Provider, ctx context.Context, url string) (bool, error) {
		_, err := p.sqsClient.GetQueueAttributes(ctx, &sqs.GetQueueAttributesInput{QueueUrl: &url})
		return found(err)
	}},
	"aws:SNS.Topic": {"arn", func(p *Provider, ctx context.Context, arn string) (bool, error) {
		_, err := p.snsClient.GetTopicAttributes(ctx, &sns.GetTopicAttributesInput{TopicArn: &arn})
		return found(err)
	}},
	"aws:DynamoDB.Table": {"name", func(p *Provider, ctx context.Context, name string) (bool, error) {
		_, err := p.dynamodbClient.DescribeTable(ctx, &dynamodb.DescribeTableInput{TableName: &name})
		return found(err)
	}},
	"aws:Lambda.Function": {"name", func(p *Provider, ctx context.Context, name string) (bool, error) {
		_, err := p.lambdaClient.GetFunction(ctx, &lambda.GetFunctionInput{FunctionName: &name})
		return found(err)
	}},
	"aws:CloudWatch.LogGroup": {"log_group_name", func(p *Provider, ctx context.Context, name string) (bool, error) {
		out, err := p.cloudwatchlogsClient.DescribeLogGroups(ctx, &cloudwatchlogs.DescribeLogGroupsInput{LogGroupNamePrefix: &name})
		if ok, err := found(err); !ok || err != nil {
			return ok, err
		}
		for _, g := range out.LogGroups {
			if aws.ToString(g.LogGroupName) == name {
				return true, nil
			}
		}
		return false, nil
	}},
	"aws:RDS.Instance": {"identifier", func(p *Provider, ctx context.Context, id string) (bool, error) {
		_, err := p.rdsClient.DescribeDBInstances(ctx, &rds.DescribeDBInstancesInput{DBInstanceIdentifier: &id})
		return found(err)
	}},
	"aws:KMS.Key": {"key_id", func(p *Provider, ctx context.Context, id string) (bool, error) {
		out, err := p.kmsClient.DescribeKey(ctx, &kms.DescribeKeyInput{KeyId: &id})
		if ok, err := found(err); !ok || err != nil {
			return ok, err
		}
		state := out.KeyMetadata.KeyState
		return state != kmstypes.KeyStatePendingDeletion && state != kmstypes.KeyStatePendingReplicaDeletion, nil
	}},
	"aws:SecretsManager.Secret": {"arn", func(p *Provider, ctx context.Context, arn string) (bool, error) {
		out, err := p.secretsmanagerClient.DescribeSecret(ctx, &secretsmanager.DescribeSecretInput{SecretId: &arn})
		if ok, err := found(err); !ok || err != nil {
			return ok, err
		}
		return out.DeletedDate == nil, nil
	}},
	"aws:ECR.Repository": {"repositoryName", func(p *Provider, ctx context.Context, name string) (bool, error) {
		_, err := p.ecrClient.DescribeRepositories(ctx, &ecr.DescribeRepositoriesInput{RepositoryNames: []string{name}})
		return found(err)
	}},
	"aws:ECS.Cluster": {"arn", func(p *Provider, ctx context.Context, arn string) (bool, error) {
		out, err := p.ecsClient.DescribeClusters(ctx, &ecs.DescribeClustersInput{Clusters: []string{arn}})
		if ok, err := found(err); !ok || err != nil {
			return ok, err
		}
		for _, c := range out.Clusters {
			if aws.ToString(c.Status) != "INACTIVE" {
				return true, nil
			}
		}
		return false, nil
	}},
}

// Read reports whether a resource still exists. Types with an existence check
// call AWS; the rest return the recorded state unchanged.
func (p *Provider) Read(ctx context.Context, req *pb.ReadRequest) (*pb.ReadResponse, error) {
	unchanged := &pb.ReadResponse{NewStateJson: req.CurrentStateJson, Exists: true}
	if len(req.CurrentStateJson) == 0 {
		if req.Id != "" {
			return p.readImport(ctx, req)
		}
		return unchanged, nil
	}
	var state map[string]any
	if err := json.Unmarshal(req.CurrentStateJson, &state); err != nil {
		return nil, fmt.Errorf("failed to unmarshal state: %w", err)
	}

	// The attribute that identifies the resource.
	check, hasCheck := existenceChecks[req.Type]
	keyAttr := check.key
	lc, hasLookup := lookupChecks[req.Type]
	if hasLookup {
		hasCheck, keyAttr = true, lc.key
	}
	if idKey, ok := ec2Tagged[req.Type]; ok && !hasCheck {
		keyAttr = idKey
	}
	key, _ := state[keyAttr].(string)
	if key == "" {
		// Nothing to look the resource up by; keep it.
		return unchanged, nil
	}
	if !hasCheck && inputReaders[req.Type] == nil {
		return unchanged, nil
	}
	if err := p.ensureClient(ctx); err != nil {
		return nil, err
	}

	if hasCheck {
		var exists bool
		var err error
		if hasLookup {
			exists, err = lc.lookup(p, ctx, stateAttrs(state))
		} else {
			exists, err = check.exists(p, ctx, key)
		}
		if err != nil {
			return nil, fmt.Errorf("failed to read %s %s: %w", req.Type, key, err)
		}
		if !exists {
			return &pb.ReadResponse{Exists: false}, nil
		}
	}

	inputs, err := p.liveInputs(ctx, req.Type, key, state, req.CurrentInputsJson)
	if err != nil {
		return nil, err
	}
	unchanged.NewInputsJson = inputs
	return unchanged, nil
}

// notFoundCodes are the error codes AWS services use for a missing resource.
var notFoundCodes = map[string]bool{
	"NotFound":                                true,
	"NoSuchBucket":                            true,
	"NoSuchEntity":                            true,
	"ResourceNotFoundException":               true,
	"InvalidVpcID.NotFound":                   true,
	"InvalidSubnetID.NotFound":                true,
	"InvalidGroup.NotFound":                   true,
	"InvalidGroupId.Malformed":                false,
	"InvalidInstanceID.NotFound":              true,
	"InvalidRouteTableID.NotFound":            true,
	"InvalidInternetGatewayID.NotFound":       true,
	"AWS.SimpleQueueService.NonExistentQueue": true,
	"QueueDoesNotExist":                       true,
	"DBInstanceNotFound":                      true,
	"DBInstanceNotFoundFault":                 true,
	"RepositoryNotFoundException":             true,
	"ClusterNotFoundException":                true,
}

// found turns a lookup error into an existence answer: (true, nil) when there
// was no error, (false, nil) when AWS says the resource doesn't exist, and the
// error otherwise.
func found(err error) (bool, error) {
	if err == nil {
		return true, nil
	}
	var ae smithy.APIError
	if errors.As(err, &ae) && notFoundCodes[ae.ErrorCode()] {
		return false, nil
	}
	var re *smithyhttp.ResponseError
	if errors.As(err, &re) && re.HTTPStatusCode() == http.StatusNotFound {
		return false, nil
	}
	return false, err
}

// readImport looks up a resource being imported by its cloud ID: the value
// of the attribute its existence check is keyed on. It returns that
// attribute as the resource's state, and the configured inputs
// (current_inputs_json) with the live values the type's reader can read.
func (p *Provider) readImport(ctx context.Context, req *pb.ReadRequest) (*pb.ReadResponse, error) {
	check, ok := existenceChecks[req.Type]
	if !ok {
		if lc, ok := lookupChecks[req.Type]; ok {
			return nil, fmt.Errorf("%s can't be imported by ID: Picklr looks it up by more than its %s", req.Type, lc.key)
		}
		return nil, fmt.Errorf("%s can't be imported: Picklr can't look it up", req.Type)
	}
	if err := p.ensureClient(ctx); err != nil {
		return nil, err
	}
	exists, err := check.exists(p, ctx, req.Id)
	if err != nil {
		return nil, fmt.Errorf("failed to read %s %s: %w", req.Type, req.Id, err)
	}
	if !exists {
		return &pb.ReadResponse{Exists: false}, nil
	}
	state := map[string]any{check.key: req.Id}
	if lookup, ok := importOutputs[req.Type]; ok {
		outputs, err := lookup(p, ctx, req.Id)
		if err != nil {
			return nil, fmt.Errorf("failed to read %s %s outputs: %w", req.Type, req.Id, err)
		}
		for k, v := range outputs {
			state[k] = v
		}
	}
	stateJSON, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	inputs, err := p.liveInputs(ctx, req.Type, req.Id, state, req.CurrentInputsJson)
	if err != nil {
		return nil, err
	}
	return &pb.ReadResponse{Exists: true, NewStateJson: stateJSON, NewInputsJson: inputs}, nil
}

// ImportKey returns the state attribute a resource of the type is imported
// by, or "" when it can't be imported by ID.
func ImportKey(typ string) string {
	return existenceChecks[typ].key
}

// HasExistenceCheck reports whether Read can tell that a resource of the type
// was deleted outside Picklr.
func HasExistenceCheck(typ string) bool {
	_, ok := existenceChecks[typ]
	_, ok2 := lookupChecks[typ]
	return ok || ok2
}
