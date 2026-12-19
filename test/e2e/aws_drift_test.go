package e2e

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/aws-sdk-go-v2/service/sns"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	sqstypes "github.com/aws/aws-sdk-go-v2/service/sqs/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const driftConfig = `amends "picklr:/Config.pkl"
import "picklr:/aws/S3.pkl"
import "picklr:/aws/EC2.pkl"
import "picklr:/aws/IAM.pkl"
import "picklr:/aws/SQS.pkl"
import "picklr:/aws/SNS.pkl"
import "picklr:/aws/Lambda.pkl"

aws {
  region = "us-east-1"
  endpoint = "%s"
  accessKey = "test"
  secretKey = "test"

  buckets { new S3.Bucket { name = "logs"; bucket = "picklr-drift-logs"; versioning = true } }
  vpcs { new EC2.Vpc { name = "main"; cidrBlock = "10.43.0.0/16"; tags { ["env"] = "prod" } } }
  roles {
    new IAM.Role {
      name = "picklr-drift-role"
      assumeRolePolicy = #"{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":{"Service":"lambda.amazonaws.com"},"Action":"sts:AssumeRole"}]}"#
      tags { ["team"] = "core" }
    }
  }
  functions {
    new Lambda.Function {
      name = "fn"
      functionName = "picklr-drift-fn"
      runtime = "nodejs20.x"
      handler = "index.handler"
      role = "ptr://aws:IAM.Role/picklr-drift-role/arn"
      code = read("fn.zip")
    }
  }
  queues { new SQS.Queue { name = "jobs"; queueName = "picklr-drift-jobs"; visibilityTimeout = 30; tags { ["team"] = "core" } } }
  topics { new SNS.Topic { name = "picklr-drift-events"; displayName = "Events" } }
}
`

// TestDrift_AWS changes attributes outside of Picklr and checks that refresh
// reports them and the next apply puts the configuration back.
func TestDrift_AWS(t *testing.T) {
	endpoint := os.Getenv(awsEndpointEnv)
	if endpoint == "" {
		t.Skipf("set %s to an AWS emulator endpoint to run", awsEndpointEnv)
	}
	t.Setenv("PICKLR_STRICT_DECODE", "1")
	resetEmulator(t, endpoint)

	ctx := context.Background()
	cfg, err := config.LoadDefaultConfig(ctx,
		config.WithRegion("us-east-1"),
		config.WithBaseEndpoint(endpoint),
		config.WithCredentialsProvider(credentials.NewStaticCredentialsProvider("test", "test", "")),
	)
	require.NoError(t, err)
	s3c := s3.NewFromConfig(cfg, func(o *s3.Options) { o.UsePathStyle = true })
	ec2c := ec2.NewFromConfig(cfg)
	iamc := iam.NewFromConfig(cfg)
	sqsc := sqs.NewFromConfig(cfg)
	snsc := sns.NewFromConfig(cfg)
	lambdac := lambda.NewFromConfig(cfg)

	dir := t.TempDir()
	writeZip(t, dir+"/fn.zip", "exports.handler = async () => 'ok';")
	writeConfig(t, dir, fmt.Sprintf(driftConfig, endpoint))
	mustRun(t, dir, "apply", "--auto-approve")

	// No false positives straight after apply.
	out := mustRun(t, dir, "refresh")
	assert.Contains(t, out, "0 drifted, 0 deleted", out)
	out = mustRun(t, dir, "plan", "--refresh")
	assert.Contains(t, out, "No changes", out)

	// Change things behind Picklr's back.
	queueURL, err := sqsc.GetQueueUrl(ctx, &sqs.GetQueueUrlInput{QueueName: aws.String("picklr-drift-jobs")})
	require.NoError(t, err)
	_, err = sqsc.SetQueueAttributes(ctx, &sqs.SetQueueAttributesInput{QueueUrl: queueURL.QueueUrl, Attributes: map[string]string{"VisibilityTimeout": "99"}})
	require.NoError(t, err)
	_, err = sqsc.TagQueue(ctx, &sqs.TagQueueInput{QueueUrl: queueURL.QueueUrl, Tags: map[string]string{"extra": "x"}})
	require.NoError(t, err)

	topics, err := snsc.ListTopics(ctx, &sns.ListTopicsInput{})
	require.NoError(t, err)
	require.Len(t, topics.Topics, 1)
	topicARN := topics.Topics[0].TopicArn
	_, err = snsc.SetTopicAttributes(ctx, &sns.SetTopicAttributesInput{TopicArn: topicARN, AttributeName: aws.String("DisplayName"), AttributeValue: aws.String("Hacked")})
	require.NoError(t, err)

	_, err = iamc.UntagRole(ctx, &iam.UntagRoleInput{RoleName: aws.String("picklr-drift-role"), TagKeys: []string{"team"}})
	require.NoError(t, err)

	_, err = s3c.PutBucketVersioning(ctx, &s3.PutBucketVersioningInput{
		Bucket:                  aws.String("picklr-drift-logs"),
		VersioningConfiguration: &s3types.VersioningConfiguration{Status: s3types.BucketVersioningStatusSuspended},
	})
	require.NoError(t, err)

	vpcs, err := ec2c.DescribeVpcs(ctx, &ec2.DescribeVpcsInput{Filters: []ec2types.Filter{{Name: aws.String("cidr"), Values: []string{"10.43.0.0/16"}}}})
	require.NoError(t, err)
	require.Len(t, vpcs.Vpcs, 1)
	vpcID := vpcs.Vpcs[0].VpcId
	_, err = ec2c.CreateTags(ctx, &ec2.CreateTagsInput{Resources: []string{*vpcID}, Tags: []ec2types.Tag{{Key: aws.String("env"), Value: aws.String("dev")}}})
	require.NoError(t, err)

	_, err = lambdac.UpdateFunctionConfiguration(ctx, &lambda.UpdateFunctionConfigurationInput{FunctionName: aws.String("picklr-drift-fn"), Handler: aws.String("other.handler")})
	require.NoError(t, err)

	out = mustRun(t, dir, "refresh")
	for _, want := range []string{
		"aws:SQS.Queue.jobs: DRIFTED", "visibility_timeout: 30 -> 99",
		"aws:SNS.Topic.picklr-drift-events: DRIFTED", "display_name",
		"aws:IAM.Role.picklr-drift-role: DRIFTED",
		"aws:S3.Bucket.logs: DRIFTED", "versioning: true -> false",
		"aws:EC2.Vpc.main: DRIFTED",
		"aws:Lambda.Function.fn: DRIFTED", "handler",
		"6 drifted, 0 deleted",
	} {
		assert.Contains(t, out, want)
	}

	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 6 changed, 0 destroyed", out)

	attrs, err := sqsc.GetQueueAttributes(ctx, &sqs.GetQueueAttributesInput{QueueUrl: queueURL.QueueUrl, AttributeNames: []sqstypes.QueueAttributeName{sqstypes.QueueAttributeNameVisibilityTimeout}})
	require.NoError(t, err)
	assert.Equal(t, "30", attrs.Attributes["VisibilityTimeout"])
	qtags, err := sqsc.ListQueueTags(ctx, &sqs.ListQueueTagsInput{QueueUrl: queueURL.QueueUrl})
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"team": "core"}, qtags.Tags)

	topicAttrs, err := snsc.GetTopicAttributes(ctx, &sns.GetTopicAttributesInput{TopicArn: topicARN})
	require.NoError(t, err)
	assert.Equal(t, "Events", topicAttrs.Attributes["DisplayName"])

	ver, err := s3c.GetBucketVersioning(ctx, &s3.GetBucketVersioningInput{Bucket: aws.String("picklr-drift-logs")})
	require.NoError(t, err)
	assert.Equal(t, s3types.BucketVersioningStatusEnabled, ver.Status)

	fn, err := lambdac.GetFunctionConfiguration(ctx, &lambda.GetFunctionConfigurationInput{FunctionName: aws.String("picklr-drift-fn")})
	require.NoError(t, err)
	assert.Equal(t, "index.handler", aws.ToString(fn.Handler))

	out = mustRun(t, dir, "plan", "--refresh")
	assert.Contains(t, out, "No changes", out)

	mustRun(t, dir, "destroy", "--auto-approve")
}
