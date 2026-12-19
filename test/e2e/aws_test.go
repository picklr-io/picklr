package e2e

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/sns"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	sqstypes "github.com/aws/aws-sdk-go-v2/service/sqs/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// awsEndpointEnv points the AWS integration test at an AWS API emulator such
// as moto (`docker run -p 5000:5000 motoserver/moto`) or LocalStack.
const awsEndpointEnv = "PICKLR_TEST_AWS_ENDPOINT"

const awsConfig = `amends "picklr:/Config.pkl"
import "picklr:/aws/S3.pkl"
import "picklr:/aws/EC2.pkl"
import "picklr:/aws/IAM.pkl"
import "picklr:/aws/SQS.pkl"
import "picklr:/aws/SNS.pkl"
import "picklr:/aws/DynamoDB.pkl"
import "picklr:/aws/Lambda.pkl"

aws {
  region = "us-east-1"
  endpoint = "%[1]s"
  accessKey = "test"
  secretKey = "test"

  buckets { new S3.Bucket { name = "logs"; bucket = "picklr-it-logs" } }
  vpcs { new EC2.Vpc { name = "main"; cidrBlock = "10.42.0.0/16"; tags { ["env"] = "%[2]s" } } }
  subnets {
    new EC2.Subnet { name = "a"; vpcId = "ptr://aws:EC2.Vpc/main/id"; cidrBlock = "10.42.1.0/24" }
  }
  securityGroups {
    new EC2.SecurityGroup { name = "picklr-it-web"; description = "%[4]s"; vpcId = "ptr://aws:EC2.Vpc/main/id" }
  }
  roles {
    new IAM.Role {
      name = "picklr-it-role"
      assumeRolePolicy = #"{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":{"Service":"lambda.amazonaws.com"},"Action":"sts:AssumeRole"}]}"#
    }
  }
  functions {
    new Lambda.Function {
      name = "fn"
      functionName = "picklr-it-fn"
      runtime = "nodejs20.x"
      handler = "index.handler"
      role = "ptr://aws:IAM.Role/picklr-it-role/arn"
      code = read("fn.zip")
    }
  }
  queues { new SQS.Queue { name = "jobs"; queueName = "picklr-it-jobs"; visibilityTimeout = %[3]d } }
  topics { new SNS.Topic { name = "picklr-it-events"; displayName = "%[2]s" } }
  tables {
    new DynamoDB.Table {
      name = "items"
      tableName = "picklr-it-items"
      attributes { new { name = "pk"; type = "S" } }
      keySchema { new { name = "pk"; type = "HASH" } }
    }
  }
}
`

func TestLifecycle_AWS(t *testing.T) {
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
	ddbc := dynamodb.NewFromConfig(cfg)
	snsc := sns.NewFromConfig(cfg)
	lambdac := lambda.NewFromConfig(cfg)

	exists := map[string]func() bool{
		"bucket": func() bool {
			_, err := s3c.HeadBucket(ctx, &s3.HeadBucketInput{Bucket: aws.String("picklr-it-logs")})
			return err == nil
		},
		"vpc": func() bool {
			out, err := ec2c.DescribeVpcs(ctx, &ec2.DescribeVpcsInput{Filters: []ec2types.Filter{
				{Name: aws.String("cidr"), Values: []string{"10.42.0.0/16"}},
			}})
			return err == nil && len(out.Vpcs) > 0
		},
		"role": func() bool {
			_, err := iamc.GetRole(ctx, &iam.GetRoleInput{RoleName: aws.String("picklr-it-role")})
			return err == nil
		},
		"queue": func() bool {
			_, err := sqsc.GetQueueUrl(ctx, &sqs.GetQueueUrlInput{QueueName: aws.String("picklr-it-jobs")})
			return err == nil
		},
		"table": func() bool {
			_, err := ddbc.DescribeTable(ctx, &dynamodb.DescribeTableInput{TableName: aws.String("picklr-it-items")})
			return err == nil
		},
	}

	dir := t.TempDir()
	writeZip(t, filepath.Join(dir, "fn.zip"), "exports.handler = async () => 1;\n")
	writeConfig(t, dir, fmt.Sprintf(awsConfig, endpoint, "one", 30, "web"))
	t.Cleanup(func() { _, _ = run(t, dir, "destroy", "--auto-approve") })

	out := mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "Resources: 9 added")
	for name, check := range exists {
		assert.True(t, check(), "%s exists after apply", name)
	}

	// Dependencies were resolved: the subnet landed in the VPC picklr created.
	subnets, err := ec2c.DescribeSubnets(ctx, &ec2.DescribeSubnetsInput{Filters: []ec2types.Filter{
		{Name: aws.String("cidr-block"), Values: []string{"10.42.1.0/24"}},
	}})
	require.NoError(t, err)
	require.Len(t, subnets.Subnets, 1)
	assert.False(t, strings.HasPrefix(aws.ToString(subnets.Subnets[0].VpcId), "ptr://"))

	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	topicARN := func() string {
		out, err := snsc.ListTopics(ctx, &sns.ListTopicsInput{})
		require.NoError(t, err)
		for _, tp := range out.Topics {
			if strings.HasSuffix(aws.ToString(tp.TopicArn), ":picklr-it-events") {
				return aws.ToString(tp.TopicArn)
			}
		}
		return ""
	}
	arnBefore := topicARN()
	require.NotEmpty(t, arnBefore)

	codeSHA := func() string {
		out, err := lambdac.GetFunction(ctx, &lambda.GetFunctionInput{FunctionName: aws.String("picklr-it-fn")})
		require.NoError(t, err)
		return aws.ToString(out.Configuration.CodeSha256)
	}
	shaBefore := codeSHA()
	vpcs := func() []ec2types.Vpc {
		out, err := ec2c.DescribeVpcs(ctx, &ec2.DescribeVpcsInput{Filters: []ec2types.Filter{
			{Name: aws.String("cidr"), Values: []string{"10.42.0.0/16"}},
		}})
		require.NoError(t, err)
		require.Len(t, out.Vpcs, 1)
		return out.Vpcs
	}
	vpcID := func() string { return aws.ToString(vpcs()[0].VpcId) }
	vpcTag := func() string {
		for _, tg := range vpcs()[0].Tags {
			if aws.ToString(tg.Key) == "env" {
				return aws.ToString(tg.Value)
			}
		}
		return ""
	}
	vpcBefore := vpcID()
	assert.Equal(t, "one", vpcTag())

	// Attributes that AWS can change in place are updated, not replaced; that
	// includes new code in the function's zip.
	writeZip(t, filepath.Join(dir, "fn.zip"), "exports.handler = async () => 2;\n")
	writeConfig(t, dir, fmt.Sprintf(awsConfig, endpoint, "two", 60, "web"))
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "aws:SNS.Topic.picklr-it-events will be updated in-place")
	assert.Contains(t, out, "aws:SQS.Queue.jobs will be updated in-place")
	assert.Contains(t, out, "aws:Lambda.Function.fn will be updated in-place")
	assert.Contains(t, out, "aws:EC2.Vpc.main will be updated in-place")
	assert.Contains(t, out, "0 added, 4 changed, 0 destroyed")
	assert.Equal(t, vpcBefore, vpcID(), "the VPC kept its identity")
	assert.Equal(t, "two", vpcTag())
	assert.NotEqual(t, shaBefore, codeSHA(), "function code was redeployed")
	assert.Equal(t, arnBefore, topicARN(), "topic kept its identity")
	attrs, err := snsc.GetTopicAttributes(ctx, &sns.GetTopicAttributesInput{TopicArn: aws.String(arnBefore)})
	require.NoError(t, err)
	assert.Equal(t, "two", attrs.Attributes["DisplayName"])
	qurl, err := sqsc.GetQueueUrl(ctx, &sqs.GetQueueUrlInput{QueueName: aws.String("picklr-it-jobs")})
	require.NoError(t, err)
	qattrs, err := sqsc.GetQueueAttributes(ctx, &sqs.GetQueueAttributesInput{
		QueueUrl: qurl.QueueUrl, AttributeNames: []sqstypes.QueueAttributeName{sqstypes.QueueAttributeNameVisibilityTimeout},
	})
	require.NoError(t, err)
	assert.Equal(t, "60", qattrs.Attributes["VisibilityTimeout"])
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// Other attributes force a replacement, and the plan says which.
	writeConfig(t, dir, fmt.Sprintf(awsConfig, endpoint, "two", 60, "web servers"))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "aws:EC2.SecurityGroup.picklr-it-web will be replaced")
	assert.Contains(t, out, "# forces replacement")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "1 added, 0 changed, 1 destroyed")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// Drift: a queue deleted outside picklr leaves the state on refresh, and
	// the next apply recreates it.
	qurl, err = sqsc.GetQueueUrl(ctx, &sqs.GetQueueUrlInput{QueueName: aws.String("picklr-it-jobs")})
	require.NoError(t, err)
	_, err = sqsc.DeleteQueue(ctx, &sqs.DeleteQueueInput{QueueUrl: qurl.QueueUrl})
	require.NoError(t, err)
	out = mustRun(t, dir, "refresh")
	assert.Contains(t, out, "aws:SQS.Queue.jobs: DELETED")
	assert.Contains(t, out, "1 deleted")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "aws:SQS.Queue.jobs will be created")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "1 added, 0 changed, 0 destroyed")
	assert.True(t, exists["queue"](), "queue recreated")

	out = mustRun(t, dir, "destroy", "--auto-approve")
	assert.Contains(t, out, "9 resources destroyed")
	for name, check := range exists {
		assert.False(t, check(), "%s is gone after destroy", name)
	}
}

// writeZip writes a zip holding index.js with the given source.
func writeZip(t *testing.T, path, source string) {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("index.js")
	require.NoError(t, err)
	_, err = w.Write([]byte(source))
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	require.NoError(t, os.WriteFile(path, buf.Bytes(), 0o644))
}
