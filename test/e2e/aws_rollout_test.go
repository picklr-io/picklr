package e2e

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/ecs"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// rolloutConfig is an ECS service running a task definition and a Lambda
// function using a layer: %[1]s is the emulator endpoint, %[2]s the
// container image and %[3]s the layer's description.
const rolloutConfig = `amends "picklr:/Config.pkl"
import "picklr:/aws/EC2.pkl"
import "picklr:/aws/ECS.pkl"
import "picklr:/aws/IAM.pkl"
import "picklr:/aws/Lambda.pkl"

aws {
  region = "us-east-1"
  endpoint = "%[1]s"
  accessKey = "test"
  secretKey = "test"

  vpcs { new EC2.Vpc { name = "main"; cidrBlock = "10.0.0.0/16" } }
  subnets { new EC2.Subnet { name = "a"; vpcId = "ptr://aws:EC2.Vpc/main/id"; cidrBlock = "10.0.1.0/24" } }
  clusters { new ECS.Cluster { name = "app"; clusterName = "picklr-rollout" } }
  taskDefinitions {
    new ECS.TaskDefinition {
      name = "web"
      family = "picklr-rollout-web"
      cpu = "256"
      memory = "512"
      containerDefinitions { new ECS.ContainerDefinition { name = "app"; image = "%[2]s"; cpu = 256; memory = 512 } }
    }
  }
  services {
    new ECS.Service {
      name = "web"
      serviceName = "picklr-rollout-web"
      cluster = "ptr://aws:ECS.Cluster/app/arn"
      taskDefinition = "ptr://aws:ECS.TaskDefinition/web/arn"
      networkConfiguration = new ECS.NetworkConfiguration { subnets { "ptr://aws:EC2.Subnet/a/id" } }
    }
  }

  roles {
    new IAM.Role {
      name = "picklr-rollout-role"
      assumeRolePolicy = #"{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":{"Service":"lambda.amazonaws.com"},"Action":"sts:AssumeRole"}]}"#
    }
  }
  layers {
    new Lambda.Layer { name = "picklr-rollout-deps"; description = "%[3]s"; code = read("layer.zip") }
  }
  functions {
    new Lambda.Function {
      name = "fn"
      functionName = "picklr-rollout-fn"
      runtime = "nodejs20.x"
      handler = "index.handler"
      role = "ptr://aws:IAM.Role/picklr-rollout-role/arn"
      code = read("fn.zip")
      layers { "ptr://aws:Lambda.Layer/picklr-rollout-deps/arn" }
    }
  }
}
`

// TestRollout_AWS changes a task definition and a layer, which registers
// a new revision and publishes a new version: the service and the function
// referencing them, whose configuration doesn't change, are updated in
// place to use the new ones.
func TestRollout_AWS(t *testing.T) {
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
	ecsc := ecs.NewFromConfig(cfg)
	lambdac := lambda.NewFromConfig(cfg)
	serviceTask := func() string {
		out, err := ecsc.DescribeServices(ctx, &ecs.DescribeServicesInput{Cluster: aws.String("picklr-rollout"), Services: []string{"picklr-rollout-web"}})
		require.NoError(t, err)
		require.Len(t, out.Services, 1)
		return aws.ToString(out.Services[0].TaskDefinition)
	}
	taskImage := func(arn string) string {
		out, err := ecsc.DescribeTaskDefinition(ctx, &ecs.DescribeTaskDefinitionInput{TaskDefinition: aws.String(arn)})
		require.NoError(t, err)
		return aws.ToString(out.TaskDefinition.ContainerDefinitions[0].Image)
	}
	functionLayers := func() []string {
		out, err := lambdac.GetFunctionConfiguration(ctx, &lambda.GetFunctionConfigurationInput{FunctionName: aws.String("picklr-rollout-fn")})
		require.NoError(t, err)
		var arns []string
		for _, l := range out.Layers {
			arns = append(arns, aws.ToString(l.Arn))
		}
		return arns
	}
	latestLayer := func() string {
		out, err := lambdac.ListLayerVersions(ctx, &lambda.ListLayerVersionsInput{LayerName: aws.String("picklr-rollout-deps")})
		require.NoError(t, err)
		require.NotEmpty(t, out.LayerVersions)
		latest := out.LayerVersions[0]
		for _, v := range out.LayerVersions {
			if v.Version > latest.Version {
				latest = v
			}
		}
		return aws.ToString(latest.LayerVersionArn)
	}

	dir := t.TempDir()
	writeZip(t, filepath.Join(dir, "fn.zip"), "exports.handler = async () => 1;\n")
	writeZip(t, filepath.Join(dir, "layer.zip"), "module.exports = {};\n")
	writeConfig(t, dir, fmt.Sprintf(rolloutConfig, endpoint, "nginx:1.26", "first"))
	mustRun(t, dir, "apply", "--auto-approve")
	t.Cleanup(func() { _, _ = run(t, dir, "destroy", "--auto-approve") })
	first := serviceTask()
	assert.Equal(t, "nginx:1.26", taskImage(first))
	firstLayer := latestLayer()
	assert.Equal(t, []string{firstLayer}, functionLayers())
	out := mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	assert.NotContains(t, out, "ERROR")

	writeConfig(t, dir, fmt.Sprintf(rolloutConfig, endpoint, "nginx:1.27", "second"))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "aws:ECS.TaskDefinition.web will be replaced")
	assert.Contains(t, out, "aws:ECS.Service.web will be updated in-place")
	assert.Contains(t, out, `task_definition = "ptr://aws:ECS.TaskDefinition/web/arn" -> "(known after apply)"`)
	assert.Contains(t, out, "aws:Lambda.Layer.picklr-rollout-deps will be replaced")
	assert.Contains(t, out, "aws:Lambda.Function.fn will be updated in-place")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "2 added, 2 changed, 2 destroyed")

	second := serviceTask()
	assert.NotEqual(t, first, second, "the service runs the new revision")
	assert.Equal(t, "nginx:1.27", taskImage(second))
	secondLayer := latestLayer()
	assert.NotEqual(t, firstLayer, secondLayer)
	assert.Equal(t, []string{secondLayer}, functionLayers(), "the function uses the new layer version")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")
}
