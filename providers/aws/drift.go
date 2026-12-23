package aws

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	dynamodbtypes "github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/rds"
	rdstypes "github.com/aws/aws-sdk-go-v2/service/rds/types"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/aws-sdk-go-v2/service/sns"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	sqstypes "github.com/aws/aws-sdk-go-v2/service/sqs/types"
	"github.com/aws/smithy-go"
)

// inputReader reads the live values of a resource's inputs. state is the
// resource's recorded state (outputs) and key its identifying attribute;
// inputs are the inputs recorded at the last apply. It returns the
// attributes it read; refresh treats a difference from inputs as drift.
//
// Readers only read attributes the type's inPlaceUpdater can change, so a
// drifted resource plans an in-place update that restores the configuration.
type inputReader func(p *Provider, ctx context.Context, key string, state, inputs map[string]any) (map[string]any, error)

var inputReaders = map[string]inputReader{
	"aws:S3.Bucket":                      readBucketInputs,
	"aws:SQS.Queue":                      readQueueInputs,
	"aws:SNS.Topic":                      readTopicInputs,
	"aws:SNS.Subscription":               readSubscriptionInputs,
	"aws:IAM.InstanceProfile":            readInstanceProfileInputs,
	"aws:IAM.PolicyAttachment":           readPolicyAttachmentInputs,
	"aws:IAM.Role":                       readRoleInputs,
	"aws:IAM.ServiceLinkedRole":          readServiceLinkedRoleInputs,
	"aws:IAM.User":                       readUserInputs,
	"aws:Lambda.Function":                readFunctionInputs,
	"aws:RDS.Instance":                   readDBInstanceInputs,
	"aws:DynamoDB.Table":                 readTableInputs,
	"aws:EC2.SecurityGroup":              readSecurityGroupInputs,
	"aws:Route53.RecordSet":              readRecordSetInputs,
	"aws:ELBv2.Listener":                 readListenerInputs,
	"aws:ELBv2.TargetGroup":              readTargetGroupInputs,
	"aws:SSM.Parameter":                  readSSMParameterInputs,
	"aws:SecretsManager.Secret":          readSecretInputs,
	"aws:IAM.Policy":                     readPolicyInputs,
	"aws:KMS.Key":                        readKeyInputs,
	"aws:ECR.Repository":                 readRepositoryInputs,
	"aws:EC2.Instance":                   readInstanceInputs,
	"aws:EFS.FileSystem":                 readFileSystemInputs,
	"aws:Redshift.Cluster":               readRedshiftClusterInputs,
	"aws:APIGatewayV2.Api":               readApiV2Inputs,
	"aws:APIGatewayV2.Route":             readRouteV2Inputs,
	"aws:APIGatewayV2.Integration":       readIntegrationV2Inputs,
	"aws:Cognito.UserPool":               readUserPoolInputs,
	"aws:Cognito.UserPoolClient":         readUserPoolClientInputs,
	"aws:Cognito.IdentityPool":           readIdentityPoolInputs,
	"aws:OpenSearch.Domain":              readOpenSearchDomainInputs,
	"aws:CloudFront.Distribution":        readDistributionInputs,
	"aws:Kinesis.Stream":                 readStreamInputs,
	"aws:EC2.Volume":                     readVolumeInputs,
	"aws:EC2.Subnet":                     readSubnetInputs,
	"aws:APIGateway.RestApi":             readRestApiInputs,
	"aws:Route53.HostedZone":             readHostedZoneInputs,
	"aws:Glue.CatalogDatabase":           readCatalogDatabaseInputs,
	"aws:EC2.RouteTable":                 readRouteTableInputs,
	"aws:VPN.VpnGateway":                 readVpnGatewayInputs,
	"aws:EC2.ElasticIP":                  readElasticIPInputs,
	"aws:EC2.InternetGateway":            readInternetGatewayInputs,
	"aws:EC2.TransitGatewayAttachment":   readTransitGatewayAttachmentInputs,
	"aws:EC2.TransitGateway":             readTransitGatewayInputs,
	"aws:AppConfig.Application":          readAppConfigApplicationInputs,
	"aws:AppConfig.ConfigurationProfile": readAppConfigProfileInputs,
	"aws:CodePipeline.Pipeline":          readPipelineInputs,
	"aws:ECS.Cluster":                    readECSClusterInputs,
	"aws:EFS.MountTarget":                readMountTargetInputs,
	"aws:ElastiCache.ReplicationGroup":   readReplicationGroupInputs,
	"aws:EKS.Cluster":                    readEKSClusterInputs,
	"aws:EKS.NodeGroup":                  readEKSNodeGroupInputs,
	"aws:EC2.VpcPeeringConnection":       readVpcPeeringConnectionInputs,
	"aws:EC2.Vpc":                        readVpcInputs,
	"aws:EC2.NetworkAcl":                 readNetworkAclInputs,
	"aws:EventBridge.Rule":               readRuleInputs,
	"aws:StepFunctions.StateMachine":     readStateMachineInputs,
	"aws:CloudTrail.Trail":               readTrailInputs,
	"aws:RDS.DBCluster":                  readDBClusterInputs,
	"aws:RDS.DBParameterGroup":           readDBParameterGroupInputs,
	"aws:RDS.DBSubnetGroup":              readDBSubnetGroupInputs,
	"aws:Route53.HealthCheck":            readHealthCheckInputs,
	"aws:KMS.Alias":                      readAliasInputs,
	"aws:S3.BucketPolicy":                readBucketPolicyInputs,
	"aws:EC2.LaunchTemplate":             readLaunchTemplateInputs,
	"aws:EC2.VpcEndpoint":                readVpcEndpointInputs,
	"aws:EventBridge.Target":             readEventTargetInputs,
	"aws:ELBv2.ListenerRule":             readListenerRuleInputs,
	"aws:ELBv2.LoadBalancer":             readLoadBalancerInputs,
	"aws:S3.BucketLifecycle":             readBucketLifecycleInputs,
	"aws:S3.BucketNotification":          readBucketNotificationInputs,
	"aws:SecretsManager.SecretPolicy":    readSecretPolicyInputs,
	"aws:WAFv2.WebACL":                   readWebACLInputs,
	"aws:WAFv2.IPSet":                    readIPSetInputs,
	"aws:WAFv2.RuleGroup":                readRuleGroupInputs,
}

func init() {
	for typ := range ec2Tagged {
		if base, ok := inputReaders[typ]; ok {
			inputReaders[typ] = mergeReaders(base, readEC2Tags)
		} else {
			inputReaders[typ] = readEC2Tags
		}
	}
}

// liveInputs returns the recorded inputs with the attributes the reader
// could read replaced by their live values, or nil when the type has no
// reader.
func (p *Provider) liveInputs(ctx context.Context, typ, key string, state map[string]any, inputsJSON []byte) ([]byte, error) {
	reader, ok := inputReaders[typ]
	if !ok || len(inputsJSON) == 0 {
		return nil, nil
	}
	var inputs map[string]any
	if err := json.Unmarshal(inputsJSON, &inputs); err != nil {
		return nil, fmt.Errorf("failed to unmarshal inputs: %w", err)
	}
	live, err := reader(p, ctx, key, state, inputs)
	if err != nil {
		return nil, fmt.Errorf("failed to read %s %s: %w", typ, key, err)
	}
	for k, v := range live {
		// Only attributes the configuration sets; an unset attribute is not drift.
		if _, ok := inputs[k]; ok {
			inputs[k] = v
		}
	}
	return json.Marshal(inputs)
}

// liveTags returns tags for comparison with the recorded ones: an empty set
// stays unset when the configuration never set tags.
func liveTags(recorded any, tags map[string]string) any {
	if len(tags) == 0 && recorded == nil {
		return nil
	}
	m := make(map[string]any, len(tags))
	for k, v := range tags {
		m[k] = v
	}
	return m
}

func readBucketInputs(p *Provider, ctx context.Context, name string, _, inputs map[string]any) (map[string]any, error) {
	live := map[string]any{}

	ver, err := p.s3Client.GetBucketVersioning(ctx, &s3.GetBucketVersioningInput{Bucket: aws.String(name)})
	if err != nil {
		return nil, err
	}
	live["versioning"] = ver.Status == s3types.BucketVersioningStatusEnabled

	tags := map[string]string{}
	out, err := p.s3Client.GetBucketTagging(ctx, &s3.GetBucketTaggingInput{Bucket: aws.String(name)})
	var ae smithy.APIError
	switch {
	case err == nil:
		for _, t := range out.TagSet {
			tags[aws.ToString(t.Key)] = aws.ToString(t.Value)
		}
	case errors.As(err, &ae) && ae.ErrorCode() == "NoSuchTagSet":
	default:
		return nil, err
	}
	live["tags"] = liveTags(inputs["tags"], tags)

	// Canned ACLs can't be read back in general; tell private and
	// public-read apart, the two this provider's users set.
	if acl, _ := inputs["acl"].(string); acl == "private" || acl == "public-read" || acl == "" {
		res, err := p.s3Client.GetBucketAcl(ctx, &s3.GetBucketAclInput{Bucket: aws.String(name)})
		if err != nil {
			return nil, err
		}
		current := "private"
		for _, g := range res.Grants {
			if g.Grantee != nil && strings.HasSuffix(aws.ToString(g.Grantee.URI), "/global/AllUsers") && g.Permission == s3types.PermissionRead {
				current = "public-read"
			}
		}
		if acl != "" || current != "private" {
			live["acl"] = current
		}
	}
	return live, nil
}

func readQueueInputs(p *Provider, ctx context.Context, _ string, state, inputs map[string]any) (map[string]any, error) {
	queueURL, _ := state["url"].(string)
	if queueURL == "" {
		return nil, nil
	}
	out, err := p.sqsClient.GetQueueAttributes(ctx, &sqs.GetQueueAttributesInput{
		QueueUrl:       aws.String(queueURL),
		AttributeNames: []sqstypes.QueueAttributeName{sqstypes.QueueAttributeNameAll},
	})
	if err != nil {
		return nil, err
	}
	live := map[string]any{}
	for attr, key := range map[string]string{
		"VisibilityTimeout":             "visibility_timeout",
		"MessageRetentionPeriod":        "message_retention_period",
		"DelaySeconds":                  "delay_seconds",
		"ReceiveMessageWaitTimeSeconds": "receive_message_wait_time_seconds",
	} {
		if v, ok := out.Attributes[attr]; ok {
			if n, err := strconv.Atoi(v); err == nil {
				live[key] = n
			}
		}
	}
	tags, err := p.sqsClient.ListQueueTags(ctx, &sqs.ListQueueTagsInput{QueueUrl: aws.String(queueURL)})
	if err != nil {
		return nil, err
	}
	live["tags"] = liveTags(inputs["tags"], tags.Tags)
	return live, nil
}

func readTopicInputs(p *Provider, ctx context.Context, _ string, state, inputs map[string]any) (map[string]any, error) {
	arn, _ := state["arn"].(string)
	if arn == "" {
		return nil, nil
	}
	out, err := p.snsClient.GetTopicAttributes(ctx, &sns.GetTopicAttributesInput{TopicArn: aws.String(arn)})
	if err != nil {
		return nil, err
	}
	live := map[string]any{}
	if _, set := inputs["display_name"].(string); set || out.Attributes["DisplayName"] != "" {
		live["display_name"] = out.Attributes["DisplayName"]
	}
	res, err := p.snsClient.ListTagsForResource(ctx, &sns.ListTagsForResourceInput{ResourceArn: aws.String(arn)})
	if err != nil {
		return nil, err
	}
	tags := map[string]string{}
	for _, t := range res.Tags {
		tags[aws.ToString(t.Key)] = aws.ToString(t.Value)
	}
	live["tags"] = liveTags(inputs["tags"], tags)
	return live, nil
}

func readRoleInputs(p *Provider, ctx context.Context, name string, _, inputs map[string]any) (map[string]any, error) {
	out, err := p.iamClient.GetRole(ctx, &iam.GetRoleInput{RoleName: aws.String(name)})
	if err != nil {
		return nil, err
	}
	live := map[string]any{}
	if doc := aws.ToString(out.Role.AssumeRolePolicyDocument); doc != "" {
		if decoded, err := url.QueryUnescape(doc); err == nil {
			doc = decoded
		}
		// IAM reformats policies; only a different policy is drift.
		recorded, _ := inputs["assume_role_policy"].(string)
		if !sameJSON(recorded, doc) {
			live["assume_role_policy"] = doc
		}
	}
	tagsOut, err := p.iamClient.ListRoleTags(ctx, &iam.ListRoleTagsInput{RoleName: aws.String(name)})
	if err != nil {
		return nil, err
	}
	tags := map[string]string{}
	for _, t := range tagsOut.Tags {
		tags[aws.ToString(t.Key)] = aws.ToString(t.Value)
	}
	live["tags"] = liveTags(inputs["tags"], tags)
	return live, nil
}

func readFunctionInputs(p *Provider, ctx context.Context, name string, _, inputs map[string]any) (map[string]any, error) {
	out, err := p.lambdaClient.GetFunctionConfiguration(ctx, &lambda.GetFunctionConfigurationInput{FunctionName: aws.String(name)})
	if err != nil {
		return nil, err
	}
	live := map[string]any{
		"runtime": string(out.Runtime),
		"handler": aws.ToString(out.Handler),
	}
	// The recorded role may still be a reference; compare resolved ARNs only.
	if recorded, _ := inputs["role"].(string); strings.HasPrefix(recorded, "arn:") {
		live["role"] = aws.ToString(out.Role)
	}
	// Optional settings are compared only when the configuration sets them,
	// since AWS fills in defaults.
	if inputs["description"] != nil {
		live["description"] = aws.ToString(out.Description)
	}
	if inputs["memory_size"] != nil && out.MemorySize != nil {
		live["memory_size"] = *out.MemorySize
	}
	if inputs["timeout"] != nil && out.Timeout != nil {
		live["timeout"] = *out.Timeout
	}
	if inputs["environment"] != nil {
		vars := map[string]any{}
		if out.Environment != nil {
			for k, v := range out.Environment.Variables {
				vars[k] = v
			}
		}
		live["environment"] = vars
	}
	// Layers are compared once resolved; references are skipped.
	if recorded, ok := inputs["layers"].([]any); ok && !hasReference(recorded) {
		layers := []any{}
		for _, l := range out.Layers {
			layers = append(layers, aws.ToString(l.Arn))
		}
		live["layers"] = layers
	}
	if inputs["tags"] != nil {
		tags, err := p.lambdaClient.ListTags(ctx, &lambda.ListTagsInput{Resource: out.FunctionArn})
		if err != nil {
			return nil, err
		}
		live["tags"] = liveTags(inputs["tags"], tags.Tags)
	}
	return live, nil
}

func readEC2Tags(p *Provider, ctx context.Context, id string, _, inputs map[string]any) (map[string]any, error) {
	tags := map[string]string{}
	pager := ec2.NewDescribeTagsPaginator(p.ec2Client, &ec2.DescribeTagsInput{
		Filters: []ec2types.Filter{{Name: aws.String("resource-id"), Values: []string{id}}},
	})
	for pager.HasMorePages() {
		page, err := pager.NextPage(ctx)
		if err != nil {
			return nil, err
		}
		for _, t := range page.Tags {
			tags[aws.ToString(t.Key)] = aws.ToString(t.Value)
		}
	}
	return map[string]any{"tags": liveTags(inputs["tags"], tags)}, nil
}

// sameJSON reports whether two JSON documents are equal ignoring formatting.
func sameJSON(a, b string) bool {
	var av, bv any
	if json.Unmarshal([]byte(a), &av) != nil || json.Unmarshal([]byte(b), &bv) != nil {
		return a == b
	}
	aj, _ := json.Marshal(av)
	bj, _ := json.Marshal(bv)
	return string(aj) == string(bj)
}

func readDBInstanceInputs(p *Provider, ctx context.Context, id string, _, inputs map[string]any) (map[string]any, error) {
	out, err := p.rdsClient.DescribeDBInstances(ctx, &rds.DescribeDBInstancesInput{DBInstanceIdentifier: &id})
	if err != nil {
		return nil, err
	}
	if len(out.DBInstances) == 0 {
		return nil, nil
	}
	db := out.DBInstances[0]
	live := map[string]any{
		"instance_class":    aws.ToString(db.DBInstanceClass),
		"allocated_storage": aws.ToInt32(db.AllocatedStorage),
	}
	// Optional settings are compared only when configured.
	if inputs["backup_retention_period"] != nil {
		live["backup_retention_period"] = aws.ToInt32(db.BackupRetentionPeriod)
	}
	if inputs["multi_az"] != nil {
		live["multi_az"] = aws.ToBool(db.MultiAZ)
	}
	if inputs["deletion_protection"] != nil {
		live["deletion_protection"] = aws.ToBool(db.DeletionProtection)
	}
	if inputs["publicly_accessible"] != nil {
		live["publicly_accessible"] = aws.ToBool(db.PubliclyAccessible)
	}
	if inputs["tags"] != nil {
		live["tags"] = liveTags(inputs["tags"], tagMap(db.TagList,
			func(t rdstypes.Tag) *string { return t.Key }, func(t rdstypes.Tag) *string { return t.Value }))
	}
	return live, nil
}

func readTableInputs(p *Provider, ctx context.Context, name string, _, inputs map[string]any) (map[string]any, error) {
	out, err := p.dynamodbClient.DescribeTable(ctx, &dynamodb.DescribeTableInput{TableName: &name})
	if err != nil {
		return nil, err
	}
	t := out.Table
	live := map[string]any{}
	billing := dynamodbtypes.BillingModeProvisioned
	if t.BillingModeSummary != nil && t.BillingModeSummary.BillingMode != "" {
		billing = t.BillingModeSummary.BillingMode
	}
	live["billing_mode"] = string(billing)
	if t.ProvisionedThroughput != nil {
		if inputs["read_capacity"] != nil {
			live["read_capacity"] = aws.ToInt64(t.ProvisionedThroughput.ReadCapacityUnits)
		}
		if inputs["write_capacity"] != nil {
			live["write_capacity"] = aws.ToInt64(t.ProvisionedThroughput.WriteCapacityUnits)
		}
	}
	if inputs["deletion_protection"] != nil {
		live["deletion_protection"] = aws.ToBool(t.DeletionProtectionEnabled)
	}
	if inputs["ttl_attribute"] != nil {
		ttl, err := p.dynamodbClient.DescribeTimeToLive(ctx, &dynamodb.DescribeTimeToLiveInput{TableName: &name})
		if err != nil {
			return nil, err
		}
		var attr any
		if d := ttl.TimeToLiveDescription; d != nil && d.TimeToLiveStatus == dynamodbtypes.TimeToLiveStatusEnabled {
			attr = aws.ToString(d.AttributeName)
		}
		live["ttl_attribute"] = attr
	}
	if inputs["point_in_time_recovery"] != nil {
		b, err := p.dynamodbClient.DescribeContinuousBackups(ctx, &dynamodb.DescribeContinuousBackupsInput{TableName: &name})
		if err != nil {
			return nil, err
		}
		on := false
		if d := b.ContinuousBackupsDescription; d != nil && d.PointInTimeRecoveryDescription != nil {
			on = d.PointInTimeRecoveryDescription.PointInTimeRecoveryStatus == dynamodbtypes.PointInTimeRecoveryStatusEnabled
		}
		live["point_in_time_recovery"] = on
	}
	if inputs["tags"] != nil {
		tags, err := p.dynamodbClient.ListTagsOfResource(ctx, &dynamodb.ListTagsOfResourceInput{ResourceArn: t.TableArn})
		if err != nil {
			return nil, err
		}
		live["tags"] = liveTags(inputs["tags"], tagMap(tags.Tags,
			func(t dynamodbtypes.Tag) *string { return t.Key }, func(t dynamodbtypes.Tag) *string { return t.Value }))
	}
	return live, nil
}
