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

// volumeSubnetConfig is a VPC with a subnet and a volume: %[1]s is the
// emulator endpoint, %[2]t the subnet's public IP mapping, %[3]d the volume
// size and %[4]s its type.
const volumeSubnetConfig = `amends "picklr:/Config.pkl"
import "picklr:/aws/EC2.pkl"

aws {
  region = "us-east-1"
  endpoint = "%[1]s"
  accessKey = "test"
  secretKey = "test"

  vpcs {
    new EC2.Vpc { name = "main"; cidrBlock = "10.0.0.0/16" }
  }
  subnets {
    new EC2.Subnet {
      name = "public"
      vpcId = "ptr://aws:EC2.Vpc/main/id"
      cidrBlock = "10.0.1.0/24"
      availabilityZone = "us-east-1a"
      mapPublicIpOnLaunch = %[2]t
    }
  }
  volumes {
    new EC2.Volume {
      name = "data"
      availabilityZone = "us-east-1a"
      size = %[3]d
      volumeType = "%[4]s"
    }
  }
}
`

// TestVolumeSubnet_AWS changes a volume's size and type and a subnet's public
// IP mapping in place, replaces a shrinking volume, and checks changes made
// outside Picklr are drift that apply undoes.
func TestVolumeSubnet_AWS(t *testing.T) {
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
	ec2c := ec2.NewFromConfig(cfg)
	volume := func() types.Volume {
		out, err := ec2c.DescribeVolumes(ctx, &ec2.DescribeVolumesInput{})
		require.NoError(t, err)
		require.Len(t, out.Volumes, 1)
		return out.Volumes[0]
	}
	subnet := func() types.Subnet {
		out, err := ec2c.DescribeSubnets(ctx, &ec2.DescribeSubnetsInput{Filters: []types.Filter{
			{Name: aws.String("cidr-block"), Values: []string{"10.0.1.0/24"}}}})
		require.NoError(t, err)
		require.Len(t, out.Subnets, 1)
		return out.Subnets[0]
	}

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(volumeSubnetConfig, endpoint, false, 8, "gp3"))
	mustRun(t, dir, "apply", "--auto-approve")
	t.Cleanup(func() { _, _ = run(t, dir, "destroy", "--auto-approve") })
	volID, subnetID := aws.ToString(volume().VolumeId), aws.ToString(subnet().SubnetId)
	out := mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	assert.NotContains(t, out, "ERROR")

	// Growing the volume, changing its type and the subnet setting update in place.
	writeConfig(t, dir, fmt.Sprintf(volumeSubnetConfig, endpoint, true, 16, "gp2"))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "aws:EC2.Volume.data will be updated in-place")
	assert.Contains(t, out, "aws:EC2.Subnet.public will be updated in-place")
	assert.NotContains(t, out, "will be replaced")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 2 changed, 0 destroyed")
	v, s := volume(), subnet()
	assert.Equal(t, volID, aws.ToString(v.VolumeId))
	assert.Equal(t, int32(16), aws.ToInt32(v.Size))
	assert.Equal(t, types.VolumeTypeGp2, v.VolumeType)
	assert.Equal(t, subnetID, aws.ToString(s.SubnetId))
	assert.True(t, aws.ToBool(s.MapPublicIpOnLaunch))
	out = mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// Changes made outside Picklr are drift, and apply restores them.
	_, err = ec2c.ModifyVolume(ctx, &ec2.ModifyVolumeInput{VolumeId: &volID, VolumeType: types.VolumeTypeIo1})
	require.NoError(t, err)
	_, err = ec2c.ModifySubnetAttribute(ctx, &ec2.ModifySubnetAttributeInput{SubnetId: &subnetID,
		MapPublicIpOnLaunch: &types.AttributeBooleanValue{Value: aws.Bool(false)}})
	require.NoError(t, err)
	out = mustRun(t, dir, "refresh")
	assert.Contains(t, out, "aws:EC2.Volume.data: DRIFTED")
	assert.Contains(t, out, "aws:EC2.Subnet.public: DRIFTED")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 2 changed, 0 destroyed")
	assert.Equal(t, types.VolumeTypeGp2, volume().VolumeType)
	assert.True(t, aws.ToBool(subnet().MapPublicIpOnLaunch))

	// Shrinking a volume can't happen in place, so it is replaced.
	writeConfig(t, dir, fmt.Sprintf(volumeSubnetConfig, endpoint, true, 10, "gp2"))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "aws:EC2.Volume.data will be replaced")
	out = mustRun(t, dir, "apply", "--auto-approve")
	v = volume()
	assert.NotEqual(t, volID, aws.ToString(v.VolumeId))
	assert.Equal(t, int32(10), aws.ToInt32(v.Size))
}
