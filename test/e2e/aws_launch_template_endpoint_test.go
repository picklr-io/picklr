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
	"github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// templateEndpointConfig is a launch template and an S3 gateway endpoint:
// %[1]s is the emulator endpoint, %[2]s the template's instance type, %[3]s
// the endpoint's route tables and %[4]s the action its policy allows.
const templateEndpointConfig = `amends "picklr:/Config.pkl"
import "picklr:/aws/EC2.pkl"

aws {
  region = "us-east-1"
  endpoint = "%[1]s"
  accessKey = "test"
  secretKey = "test"

  vpcs { new EC2.Vpc { name = "net"; cidrBlock = "10.0.0.0/16" } }
  routeTables {
    new EC2.RouteTable { name = "a"; vpcId = "ptr://aws:EC2.Vpc/net/id" }
    new EC2.RouteTable { name = "b"; vpcId = "ptr://aws:EC2.Vpc/net/id" }
  }
  launchTemplates {
    new EC2.LaunchTemplate { name = "web"; imageId = "ami-12c6146b"; instanceType = "%[2]s" }
  }
  vpcEndpoints {
    new EC2.VpcEndpoint {
      name = "s3"
      vpcId = "ptr://aws:EC2.Vpc/net/id"
      serviceName = "com.amazonaws.us-east-1.s3"
      routeTableIds { %[3]s }
      policy = #"{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":"*","Action":"%[4]s","Resource":"*"}]}"#
    }
  }
}
`

// TestLaunchTemplateAndEndpoint_AWS changes a launch template (a new default
// version) and an endpoint's route tables and policy in place, and checks
// changes made outside Picklr are drift that apply undoes.
func TestLaunchTemplateAndEndpoint_AWS(t *testing.T) {
	endpoint := os.Getenv(awsEndpointEnv)
	if endpoint == "" {
		t.Skipf("set %s to an AWS emulator endpoint to run", awsEndpointEnv)
	}
	t.Setenv("PICKLR_STRICT_DECODE", "1")
	resetEmulator(t, endpoint)

	ctx := context.Background()
	cfg, err := config.LoadDefaultConfig(ctx, config.WithRegion("us-east-1"), config.WithBaseEndpoint(endpoint),
		config.WithCredentialsProvider(credentials.NewStaticCredentialsProvider("test", "test", "")))
	require.NoError(t, err)
	ec := ec2.NewFromConfig(cfg)
	template := func() types.LaunchTemplate {
		out, err := ec.DescribeLaunchTemplates(ctx, &ec2.DescribeLaunchTemplatesInput{LaunchTemplateNames: []string{"web"}})
		require.NoError(t, err)
		return out.LaunchTemplates[0]
	}
	defaultType := func() types.InstanceType {
		out, err := ec.DescribeLaunchTemplateVersions(ctx, &ec2.DescribeLaunchTemplateVersionsInput{
			LaunchTemplateName: aws.String("web"), Versions: []string{"$Default"}})
		require.NoError(t, err)
		return out.LaunchTemplateVersions[0].LaunchTemplateData.InstanceType
	}
	vpce := func() types.VpcEndpoint {
		out, err := ec.DescribeVpcEndpoints(ctx, &ec2.DescribeVpcEndpointsInput{})
		require.NoError(t, err)
		require.Len(t, out.VpcEndpoints, 1)
		return out.VpcEndpoints[0]
	}

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(templateEndpointConfig, endpoint, "t3.micro", `"ptr://aws:EC2.RouteTable/a/id"`, "s3:GetObject"))
	mustRun(t, dir, "apply", "--auto-approve")
	t.Cleanup(func() { _, _ = run(t, dir, "destroy", "--auto-approve") })
	ltID := aws.ToString(template().LaunchTemplateId)
	epID := aws.ToString(vpce().VpcEndpointId)
	out := mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	assert.NotContains(t, out, "ERROR")

	// A new instance type, route table and policy change both in place.
	writeConfig(t, dir, fmt.Sprintf(templateEndpointConfig, endpoint, "t3.small",
		`"ptr://aws:EC2.RouteTable/a/id"; "ptr://aws:EC2.RouteTable/b/id"`, "s3:*"))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "aws:EC2.LaunchTemplate.web will be updated in-place")
	assert.Contains(t, out, "aws:EC2.VpcEndpoint.s3 will be updated in-place")
	assert.NotContains(t, out, "will be replaced")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 2 changed, 0 destroyed")
	lt := template()
	assert.Equal(t, ltID, aws.ToString(lt.LaunchTemplateId), "same template")
	assert.Equal(t, int64(2), aws.ToInt64(lt.DefaultVersionNumber))
	assert.Equal(t, types.InstanceType("t3.small"), defaultType())
	ep := vpce()
	assert.Equal(t, epID, aws.ToString(ep.VpcEndpointId), "same endpoint")
	assert.Len(t, ep.RouteTableIds, 2)
	assert.Contains(t, aws.ToString(ep.PolicyDocument), `"s3:*"`)
	out = mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// Changes outside Picklr are drift, and apply restores the configuration.
	_, err = ec.ModifyLaunchTemplate(ctx, &ec2.ModifyLaunchTemplateInput{LaunchTemplateId: aws.String(ltID), DefaultVersion: aws.String("1")})
	require.NoError(t, err)
	_, err = ec.ModifyVpcEndpoint(ctx, &ec2.ModifyVpcEndpointInput{VpcEndpointId: aws.String(epID),
		PolicyDocument: aws.String(`{"Version":"2012-10-17","Statement":[{"Effect":"Deny","Principal":"*","Action":"s3:*","Resource":"*"}]}`)})
	require.NoError(t, err)
	out = mustRun(t, dir, "refresh")
	assert.Contains(t, out, "aws:EC2.LaunchTemplate.web: DRIFTED")
	assert.Contains(t, out, "instance_type")
	assert.Contains(t, out, "aws:EC2.VpcEndpoint.s3: DRIFTED")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 2 changed, 0 destroyed")
	assert.Equal(t, types.InstanceType("t3.small"), defaultType())
	assert.Contains(t, aws.ToString(vpce().PolicyDocument), `"s3:*"`)
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")
}
