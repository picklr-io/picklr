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

// instanceConfig is an EC2 instance: %[1]s is the emulator endpoint, %[2]s its
// type and %[3]s its Name tag.
const instanceConfig = `amends "picklr:/Config.pkl"
import "picklr:/aws/EC2.pkl"

aws {
  region = "us-east-1"
  endpoint = "%[1]s"
  accessKey = "test"
  secretKey = "test"

  instances {
    new EC2.Instance {
      name = "app"
      ami = "ami-12c6146b"
      instanceType = "%[2]s"
      tags { ["Name"] = "%[3]s" }
    }
  }
}
`

// TestInstanceType_AWS resizes an instance in place, together with a tag
// change, and checks a type changed outside Picklr is drift that apply
// undoes.
func TestInstanceType_AWS(t *testing.T) {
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
	instance := func() types.Instance {
		out, err := ec2c.DescribeInstances(ctx, &ec2.DescribeInstancesInput{Filters: []types.Filter{
			{Name: aws.String("instance-state-name"), Values: []string{"pending", "running", "stopping", "stopped"}}}})
		require.NoError(t, err)
		require.Len(t, out.Reservations, 1)
		require.Len(t, out.Reservations[0].Instances, 1)
		return out.Reservations[0].Instances[0]
	}
	nameTag := func(i types.Instance) string {
		for _, tg := range i.Tags {
			if aws.ToString(tg.Key) == "Name" {
				return aws.ToString(tg.Value)
			}
		}
		return ""
	}

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(instanceConfig, endpoint, "t3.micro", "app"))
	mustRun(t, dir, "apply", "--auto-approve")
	t.Cleanup(func() { _, _ = run(t, dir, "destroy", "--auto-approve") })
	id := aws.ToString(instance().InstanceId)
	out := mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	assert.NotContains(t, out, "ERROR")

	// The type and a tag change in place: same instance, running again.
	writeConfig(t, dir, fmt.Sprintf(instanceConfig, endpoint, "t3.large", "app-large"))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "aws:EC2.Instance.app will be updated in-place")
	assert.NotContains(t, out, "will be replaced")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	i := instance()
	assert.Equal(t, id, aws.ToString(i.InstanceId))
	assert.Equal(t, types.InstanceTypeT3Large, i.InstanceType)
	assert.Equal(t, types.InstanceStateNameRunning, i.State.Name)
	assert.Equal(t, "app-large", nameTag(i))
	out = mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// A tag-only change doesn't stop the instance.
	writeConfig(t, dir, fmt.Sprintf(instanceConfig, endpoint, "t3.large", "app-renamed"))
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	assert.Equal(t, "app-renamed", nameTag(instance()))

	// A type changed outside Picklr is drift, and apply restores it.
	_, err = ec2c.StopInstances(ctx, &ec2.StopInstancesInput{InstanceIds: []string{id}})
	require.NoError(t, err)
	_, err = ec2c.ModifyInstanceAttribute(ctx, &ec2.ModifyInstanceAttributeInput{InstanceId: &id,
		InstanceType: &types.AttributeValue{Value: aws.String("t3.small")}})
	require.NoError(t, err)
	out = mustRun(t, dir, "refresh")
	assert.Contains(t, out, "aws:EC2.Instance.app: DRIFTED")
	assert.Contains(t, out, "instance_type")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	i = instance()
	assert.Equal(t, id, aws.ToString(i.InstanceId))
	assert.Equal(t, types.InstanceTypeT3Large, i.InstanceType)
	assert.Equal(t, types.InstanceStateNameStopped, i.State.Name, "a stopped instance stays stopped")
}
