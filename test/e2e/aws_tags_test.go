package e2e

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	iamtypes "github.com/aws/aws-sdk-go-v2/service/iam/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// taggedConfig declares taggable resources of many types. %[1]s is the
// emulator endpoint, %[2]s the value of the "env" tag and %[3]s extra tag
// entries. Moto can't tag Cognito pools, API Gateway v2 stages or Global
// Accelerators, and files an SES identity's creation tags under the wrong
// ARN, so those types are left out.
const taggedConfig = `amends "picklr:/Config.pkl"
import "picklr:/aws/ACM.pkl"
import "picklr:/aws/APIGatewayV2.pkl"
import "picklr:/aws/AppConfig.pkl"
import "picklr:/aws/Athena.pkl"
import "picklr:/aws/EC2.pkl"
import "picklr:/aws/EFS.pkl"
import "picklr:/aws/Glue.pkl"
import "picklr:/aws/IAM.pkl"
import "picklr:/aws/Kinesis.pkl"
import "picklr:/aws/OpenSearch.pkl"
import "picklr:/aws/RDS.pkl"
import "picklr:/aws/Redshift.pkl"
import "picklr:/aws/SSM.pkl"
import "picklr:/aws/StepFunctions.pkl"
import "picklr:/aws/VPN.pkl"
import "picklr:/aws/WAFv2.pkl"

local myTags = new Mapping<String, String> {
  ["env"] = "%[2]s"
  %[3]s
}

aws {
  region = "us-east-1"
  endpoint = "%[1]s"
  accessKey = "test"
  secretKey = "test"

  vpcs { new EC2.Vpc { name = "tags"; cidrBlock = "10.70.0.0/16" } }
  subnets {
    new EC2.Subnet { name = "tags-a"; vpcId = "ptr://aws:EC2.Vpc/tags/id"; cidrBlock = "10.70.1.0/24"; availabilityZone = "us-east-1a" }
    new EC2.Subnet { name = "tags-b"; vpcId = "ptr://aws:EC2.Vpc/tags/id"; cidrBlock = "10.70.2.0/24"; availabilityZone = "us-east-1b" }
  }
  roles {
    new IAM.Role {
      name = "picklr-tags-role"
      assumeRolePolicy = #"{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":{"Service":"states.amazonaws.com"},"Action":"sts:AssumeRole"}]}"#
    }
  }

  users { new IAM.User { name = "picklr-tags-user"; tags = myTags } }
  dbParameterGroups { new RDS.DBParameterGroup { name = "picklr-tags-pg"; family = "postgres16"; description = "tags"; tags = myTags } }
  dbSubnetGroups {
    new RDS.DBSubnetGroup {
      name = "picklr-tags-subnets"
      subnetIds { "ptr://aws:EC2.Subnet/tags-a/id"; "ptr://aws:EC2.Subnet/tags-b/id" }
      tags = myTags
    }
  }
  redshiftSubnetGroups {
    new Redshift.SubnetGroup {
      name = "warehouse"
      clusterSubnetGroupName = "picklr-tags-warehouse"
      description = "tags"
      subnetIds { "ptr://aws:EC2.Subnet/tags-a/id" }
      tags = myTags
    }
  }
  streams { new Kinesis.Stream { name = "picklr-tags-stream"; shardCount = 1; tags = myTags } }
  ssmParameters { new SSM.Parameter { name = "param"; parameterName = "/picklr-tags/param"; value = "v"; tags = myTags } }
  stateMachines {
    new StepFunctions.StateMachine {
      name = "picklr-tags-flow"
      roleArn = "ptr://aws:IAM.Role/picklr-tags-role/arn"
      definition = #"{"StartAt":"Done","States":{"Done":{"Type":"Succeed"}}}"#
      tags = myTags
    }
  }
  fileSystems { new EFS.FileSystem { name = "shared"; creationToken = "picklr-tags-fs"; tags = myTags } }
  openSearchDomains { new OpenSearch.Domain { name = "search"; domainName = "picklr-tags"; tags = myTags } }

  certificates { new ACM.Certificate { name = "cert"; domainName = "tags.example.com"; validationMethod = "DNS"; tags = myTags } }
  apiV2s { new APIGatewayV2.Api { name = "api"; apiName = "picklr-tags-api"; tags = myTags } }
  appConfigApplications { new AppConfig.Application { name = "picklr-tags-app"; tags = myTags } }
  workgroups { new Athena.Workgroup { name = "picklr-tags-wg"; tags = myTags } }
  ipSets { new WAFv2.IPSet { name = "office"; ipSetName = "picklr-tags-office"; addresses { "203.0.113.0/24" }; tags = myTags } }
  vpnGateways { new VPN.VpnGateway { name = "vgw"; tags = myTags } }
  customerGateways { new VPN.CustomerGateway { name = "cgw"; bgpAsn = 65000; ipAddress = "198.51.100.7"; tags = myTags } }
}
`

// TestTags_AWS changes tags on every taggable type in taggedConfig and checks
// the change updates each resource in place, and that a tag changed outside
// Picklr is drift that the next apply undoes.
func TestTags_AWS(t *testing.T) {
	endpoint := os.Getenv(awsEndpointEnv)
	if endpoint == "" {
		t.Skipf("set %s to an AWS emulator endpoint to run", awsEndpointEnv)
	}
	t.Setenv("PICKLR_STRICT_DECODE", "1")
	resetEmulator(t, endpoint)

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(taggedConfig, endpoint, "one", ""))
	mustRun(t, dir, "apply", "--auto-approve")
	t.Cleanup(func() { _, _ = run(t, dir, "destroy", "--auto-approve") })

	// Every tagged resource refreshes without drift.
	out := mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	assert.NotContains(t, out, "ERROR")

	tagged := regexp.MustCompile(`(aws:\S+) will be updated in-place`)

	// Changing a tag value and adding a tag updates in place.
	writeConfig(t, dir, fmt.Sprintf(taggedConfig, endpoint, "two", `["team"] = "data"`))
	out = mustRun(t, dir, "plan")
	assert.NotContains(t, out, "will be replaced")
	updated := tagged.FindAllStringSubmatch(out, -1)
	assert.Len(t, updated, strings.Count(taggedConfig, "tags = myTags"), "every tagged resource updates in place:\n%s", out)
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added")
	assert.Contains(t, out, "0 destroyed")
	out = mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED", "live tags match the configuration")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// Removing a tag updates in place too.
	writeConfig(t, dir, fmt.Sprintf(taggedConfig, endpoint, "two", ""))
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added")
	assert.Contains(t, out, "0 destroyed")
	out = mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")

	// A tag changed outside Picklr is drift, and apply restores it.
	ctx := context.Background()
	cfg, err := config.LoadDefaultConfig(ctx, config.WithRegion("us-east-1"), config.WithBaseEndpoint(endpoint),
		config.WithCredentialsProvider(credentials.NewStaticCredentialsProvider("test", "test", "")))
	require.NoError(t, err)
	iamc := iam.NewFromConfig(cfg)
	_, err = iamc.TagUser(ctx, &iam.TagUserInput{UserName: aws.String("picklr-tags-user"),
		Tags: []iamtypes.Tag{{Key: aws.String("env"), Value: aws.String("hacked")}}})
	require.NoError(t, err)
	out = mustRun(t, dir, "refresh")
	assert.Contains(t, out, "aws:IAM.User.picklr-tags-user: DRIFTED")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "1 changed, 0 destroyed")
	tags, err := iamc.ListUserTags(ctx, &iam.ListUserTagsInput{UserName: aws.String("picklr-tags-user")})
	require.NoError(t, err)
	require.Len(t, tags.Tags, 1)
	assert.Equal(t, "two", aws.ToString(tags.Tags[0].Value))
}
