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
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// eipAssociationConfig is an Elastic IP associated with one of two
// instances: %[1]s is the emulator endpoint and %[2]s the association.
const eipAssociationConfig = `amends "picklr:/Config.pkl"
import "picklr:/aws/EC2.pkl"

aws {
  region = "us-east-1"
  endpoint = "%[1]s"
  accessKey = "test"
  secretKey = "test"

  instances {
    for (n in List("blue", "green")) {
      new EC2.Instance { name = n; ami = "ami-12c6146b"; instanceType = "t3.micro"; tags { ["Name"] = n } }
    }
  }
  elasticIPs {
    new EC2.ElasticIP {
      name = "web"
      %[2]s
      tags { ["Name"] = "web" }
    }
  }
}
`

// TestElasticIPAssociation_AWS moves an Elastic IP between instances in
// place, and checks an address disassociated outside Picklr is drift that
// apply undoes, though the instance is a reference.
func TestElasticIPAssociation_AWS(t *testing.T) {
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
	client := ec2.NewFromConfig(cfg)
	address := func() ec2types.Address {
		out, err := client.DescribeAddresses(ctx, &ec2.DescribeAddressesInput{})
		require.NoError(t, err)
		require.Len(t, out.Addresses, 1)
		return out.Addresses[0]
	}
	instance := func(name string) string {
		out, err := client.DescribeInstances(ctx, &ec2.DescribeInstancesInput{Filters: []ec2types.Filter{
			{Name: aws.String("tag:Name"), Values: []string{name}},
			{Name: aws.String("instance-state-name"), Values: []string{"running", "pending"}},
		}})
		require.NoError(t, err)
		require.Len(t, out.Reservations, 1)
		return aws.ToString(out.Reservations[0].Instances[0].InstanceId)
	}

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(eipAssociationConfig, endpoint, `instanceId = "ptr://aws:EC2.Instance/blue/id"`))
	mustRun(t, dir, "apply", "--auto-approve")
	t.Cleanup(func() { _, _ = run(t, dir, "destroy", "--auto-approve") })
	a := address()
	ip := aws.ToString(a.PublicIp)
	assert.Equal(t, instance("blue"), aws.ToString(a.InstanceId))
	require.Len(t, a.Tags, 1, "tags are set on create")
	assert.Equal(t, "web", aws.ToString(a.Tags[0].Value))
	out := mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	assert.NotContains(t, out, "ERROR")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// A new instance moves the address in place.
	writeConfig(t, dir, fmt.Sprintf(eipAssociationConfig, endpoint, `instanceId = "ptr://aws:EC2.Instance/green/id"`))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "aws:EC2.ElasticIP.web will be updated in-place")
	assert.NotContains(t, out, "will be replaced")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	a = address()
	assert.Equal(t, ip, aws.ToString(a.PublicIp), "same address")
	assert.Equal(t, instance("green"), aws.ToString(a.InstanceId))
	out = mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// An address disassociated outside Picklr is drift, and apply restores it.
	_, err = client.DisassociateAddress(ctx, &ec2.DisassociateAddressInput{AssociationId: a.AssociationId})
	require.NoError(t, err)
	out = mustRun(t, dir, "refresh")
	assert.Contains(t, out, "aws:EC2.ElasticIP.web: DRIFTED")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	assert.Equal(t, instance("green"), aws.ToString(address().InstanceId))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// Removing the association disassociates the address, and destroy
	// releases it.
	writeConfig(t, dir, fmt.Sprintf(eipAssociationConfig, endpoint, ``))
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	assert.Empty(t, aws.ToString(address().InstanceId))
}
