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
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	ssmtypes "github.com/aws/aws-sdk-go-v2/service/ssm/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// awsDataConfig reads every AWS data source and tags a bucket with what
// they found: %[1]s is the endpoint.
const awsDataConfig = `amends "picklr:/Config.pkl"
import "picklr:/aws/S3.pkl"
import "picklr:/aws/Data.pkl"

local me = new Data.CallerIdentity { name = "me" }
local zones = new Data.AvailabilityZones { name = "zones"; state = "available" }
local default_vpc = new Data.Vpc { name = "default"; default = true }
local tagged = new Data.Vpc { name = "tagged"; tags { ["Name"] = "picklr-data" } }
local subnets = new Data.Subnets { name = "tagged"; vpcId = tagged.output("id") }
local ami = new Data.Ami { name = "linux"; owners { "amazon" } }
local param = new Data.SsmParameter { name = "release"; parameterName = "/picklr/release" }
local existing = new Data.Bucket { name = "existing"; bucket = "picklr-data-existing" }

data { me; zones; default_vpc; tagged; subnets; ami; param; existing }

aws {
  region = "us-east-1"
  endpoint = "%[1]s"
  accessKey = "test"
  secretKey = "test"
  buckets {
    new S3.Bucket {
      name = "tagged"
      bucket = "picklr-data-tagged"
      tags {
        ["account"] = me.output("account_id")
        ["release"] = param.output("value")
      }
    }
  }
}

outputs {
  ["region"] = me.output("region")
  ["first_zone"] = zones.output("names")
  ["default_vpc"] = default_vpc.output("is_default")
  ["vpc"] = tagged.output("id")
  ["subnets"] = subnets.output("ids")
  ["first_subnet"] = subnets.output("ids[0]")
  ["ami"] = ami.output("id")
  ["bucket_arn"] = existing.output("arn")
}
`

// TestDataSources_AWS reads each AWS data source against the emulator,
// and checks that a changed SSM parameter updates the bucket tagged with
// it in place.
func TestDataSources_AWS(t *testing.T) {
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
		config.WithCredentialsProvider(credentials.NewStaticCredentialsProvider("test", "test", "")))
	require.NoError(t, err)
	ec2c := ec2.NewFromConfig(cfg)
	ssmc := ssm.NewFromConfig(cfg)

	vpc, err := ec2c.CreateVpc(ctx, &ec2.CreateVpcInput{
		CidrBlock: aws.String("10.42.0.0/16"),
		TagSpecifications: []ec2types.TagSpecification{{
			ResourceType: ec2types.ResourceTypeVpc,
			Tags:         []ec2types.Tag{{Key: aws.String("Name"), Value: aws.String("picklr-data")}},
		}},
	})
	require.NoError(t, err)
	vpcID := aws.ToString(vpc.Vpc.VpcId)
	var subnetIDs []string
	for _, cidr := range []string{"10.42.1.0/24", "10.42.2.0/24"} {
		s, err := ec2c.CreateSubnet(ctx, &ec2.CreateSubnetInput{VpcId: aws.String(vpcID), CidrBlock: aws.String(cidr)})
		require.NoError(t, err)
		subnetIDs = append(subnetIDs, aws.ToString(s.Subnet.SubnetId))
	}
	putParam := func(v string) {
		_, err := ssmc.PutParameter(ctx, &ssm.PutParameterInput{
			Name: aws.String("/picklr/release"), Value: aws.String(v), Type: ssmtypes.ParameterTypeString, Overwrite: aws.Bool(true),
		})
		require.NoError(t, err)
	}
	putParam("v1")
	_, err = s3Client(t, endpoint).CreateBucket(ctx, &s3.CreateBucketInput{Bucket: aws.String("picklr-data-existing")})
	require.NoError(t, err)

	dir := t.TempDir()
	mustRun(t, dir, "init")
	writeConfig(t, dir, fmt.Sprintf(awsDataConfig, endpoint))
	out := mustRun(t, dir, "plan")
	assert.Contains(t, out, `"release":"v1"`)
	mustRun(t, dir, "apply", "--auto-approve")

	out = mustRun(t, dir, "output", "--json")
	assert.Contains(t, out, `"region": "us-east-1"`)
	assert.Contains(t, out, `"us-east-1a"`)
	assert.Contains(t, out, `"default_vpc": true`)
	assert.Contains(t, out, vpcID)
	for _, id := range subnetIDs {
		assert.Contains(t, out, id)
	}
	first := subnetIDs[0]
	if subnetIDs[1] < first {
		first = subnetIDs[1]
	}
	assert.Contains(t, out, `"first_subnet": "`+first+`"`)
	assert.Contains(t, out, `"ami": "ami-`)
	assert.Contains(t, out, `"bucket_arn": "arn:aws:s3:::picklr-data-existing"`)
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// A new parameter value is an in-place tag update.
	putParam("v2")
	out = mustRun(t, dir, "refresh")
	assert.Contains(t, out, "aws:Data.SsmParameter.release: CHANGED")
	assert.Contains(t, out, `value: "v1" -> "v2"`)
	assert.Contains(t, out, "aws:Data.CallerIdentity.me: OK")
	out = mustRun(t, dir, "state", "show", "aws:Data.SsmParameter.release")
	assert.Contains(t, out, `value = "v2"`)
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "aws:S3.Bucket.tagged will be updated in-place")
	assert.Contains(t, out, `"release":"v2"`)
	mustRun(t, dir, "apply", "--auto-approve")
	tags, err := s3Client(t, endpoint).GetBucketTagging(ctx, &s3.GetBucketTaggingInput{Bucket: aws.String("picklr-data-tagged")})
	require.NoError(t, err)
	got := map[string]string{}
	for _, tag := range tags.TagSet {
		got[aws.ToString(tag.Key)] = aws.ToString(tag.Value)
	}
	assert.Equal(t, "v2", got["release"])
	assert.NotEmpty(t, got["account"])

	mustRun(t, dir, "destroy", "--auto-approve")
}
