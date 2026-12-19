package e2e

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/autoscaling"
	"github.com/aws/aws-sdk-go-v2/service/ecs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// scalingConfig has an Auto Scaling group and an ECS service. %[1]s is the
// emulator endpoint; %[2]d, %[3]d and %[4]d the group's min, max and desired
// size; %[5]d the service's desired count and %[6]s the task definition it runs.
const scalingConfig = `amends "picklr:/Config.pkl"
import "picklr:/aws/AutoScaling.pkl"
import "picklr:/aws/EC2.pkl"
import "picklr:/aws/ECS.pkl"

aws {
  region = "us-east-1"
  endpoint = "%[1]s"
  accessKey = "test"
  secretKey = "test"

  vpcs { new EC2.Vpc { name = "scale"; cidrBlock = "10.80.0.0/16" } }
  subnets {
    new EC2.Subnet { name = "scale-a"; vpcId = "ptr://aws:EC2.Vpc/scale/id"; cidrBlock = "10.80.1.0/24"; availabilityZone = "us-east-1a" }
  }
  launchTemplates {
    new EC2.LaunchTemplate { name = "picklr-scale-lt"; imageId = "ami-12345678"; instanceType = "t3.micro" }
  }
  autoScalingGroups {
    new AutoScaling.AutoScalingGroup {
      name = "picklr-scale-asg"
      launchTemplateName = "ptr://aws:EC2.LaunchTemplate/picklr-scale-lt/name"
      minSize = %[2]d
      maxSize = %[3]d
      desiredCapacity = %[4]d
      vpcZoneIdentifier { "ptr://aws:EC2.Subnet/scale-a/id" }
    }
  }

  clusters { new ECS.Cluster { name = "scale"; clusterName = "picklr-scale" } }
  taskDefinitions {
    for (fam in List("picklr-scale-v1", "picklr-scale-v2")) {
      new ECS.TaskDefinition {
        name = fam
        family = fam
        cpu = "256"
        memory = "512"
        networkMode = "awsvpc"
        containerDefinitions { new ECS.ContainerDefinition { name = "app"; image = "nginx:latest"; cpu = 256; memory = 512 } }
      }
    }
  }
  services {
    new ECS.Service {
      name = "web"
      serviceName = "picklr-scale-web"
      cluster = "ptr://aws:ECS.Cluster/scale/arn"
      taskDefinition = "ptr://aws:ECS.TaskDefinition/%[6]s/arn"
      desiredCount = %[5]d
      networkConfiguration = new ECS.NetworkConfiguration { subnets { "ptr://aws:EC2.Subnet/scale-a/id" } }
    }
  }
}
`

// TestScaling_AWS resizes an Auto Scaling group and an ECS service and checks
// both update in place, and that capacity changed outside Picklr is drift
// that apply undoes.
func TestScaling_AWS(t *testing.T) {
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
	asc := autoscaling.NewFromConfig(cfg)
	ecsc := ecs.NewFromConfig(cfg)
	group := func() (min, max, desired int32) {
		out, err := asc.DescribeAutoScalingGroups(ctx, &autoscaling.DescribeAutoScalingGroupsInput{AutoScalingGroupNames: []string{"picklr-scale-asg"}})
		require.NoError(t, err)
		require.Len(t, out.AutoScalingGroups, 1)
		g := out.AutoScalingGroups[0]
		return aws.ToInt32(g.MinSize), aws.ToInt32(g.MaxSize), aws.ToInt32(g.DesiredCapacity)
	}
	service := func() (desired int32, taskDef string) {
		out, err := ecsc.DescribeServices(ctx, &ecs.DescribeServicesInput{Cluster: aws.String("picklr-scale"), Services: []string{"picklr-scale-web"}})
		require.NoError(t, err)
		require.Len(t, out.Services, 1)
		return out.Services[0].DesiredCount, aws.ToString(out.Services[0].TaskDefinition)
	}

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(scalingConfig, endpoint, 1, 3, 2, 1, "picklr-scale-v1"))
	mustRun(t, dir, "apply", "--auto-approve")
	t.Cleanup(func() { _, _ = run(t, dir, "destroy", "--auto-approve") })
	out := mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	assert.NotContains(t, out, "ERROR")

	// Resizing and switching the task definition update in place.
	writeConfig(t, dir, fmt.Sprintf(scalingConfig, endpoint, 2, 5, 4, 3, "picklr-scale-v2"))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "aws:AutoScaling.AutoScalingGroup.picklr-scale-asg will be updated in-place")
	assert.Contains(t, out, "aws:ECS.Service.web will be updated in-place")
	assert.NotContains(t, out, "will be replaced")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 2 changed, 0 destroyed")
	min, max, desired := group()
	assert.Equal(t, [3]int32{2, 5, 4}, [3]int32{min, max, desired})
	count, taskDef := service()
	assert.EqualValues(t, 3, count)
	assert.Contains(t, taskDef, "picklr-scale-v2")
	out = mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// Capacity changed outside Picklr is drift, and apply restores it.
	_, err = asc.SetDesiredCapacity(ctx, &autoscaling.SetDesiredCapacityInput{AutoScalingGroupName: aws.String("picklr-scale-asg"), DesiredCapacity: aws.Int32(5)})
	require.NoError(t, err)
	_, err = ecsc.UpdateService(ctx, &ecs.UpdateServiceInput{Cluster: aws.String("picklr-scale"), Service: aws.String("picklr-scale-web"), DesiredCount: aws.Int32(0)})
	require.NoError(t, err)
	out = mustRun(t, dir, "refresh")
	assert.Contains(t, out, "aws:AutoScaling.AutoScalingGroup.picklr-scale-asg: DRIFTED")
	assert.Contains(t, out, "aws:ECS.Service.web: DRIFTED")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 2 changed, 0 destroyed")
	_, _, desired = group()
	assert.EqualValues(t, 4, desired)
	count, _ = service()
	assert.EqualValues(t, 3, count)
}
