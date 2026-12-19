package e2e

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/eventbridge"
	ebtypes "github.com/aws/aws-sdk-go-v2/service/eventbridge/types"
	"github.com/aws/aws-sdk-go-v2/service/sfn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// rulesWorkflowsConfig is a role, a state machine and a schedule rule: %[1]s
// is the emulator endpoint, %[2]s the state the machine passes through,
// %[3]s the rule's schedule and %[4]s its other settings.
const rulesWorkflowsConfig = `amends "picklr:/Config.pkl"
import "picklr:/aws/IAM.pkl"
import "picklr:/aws/StepFunctions.pkl"
import "picklr:/aws/EventBridge.pkl"

aws {
  region = "us-east-1"
  endpoint = "%[1]s"
  accessKey = "test"
  secretKey = "test"

  roles {
    new IAM.Role {
      name = "flow"
      assumeRolePolicy = #"{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":{"Service":"states.amazonaws.com"},"Action":"sts:AssumeRole"}]}"#
    }
  }
  stateMachines {
    new StepFunctions.StateMachine {
      name = "nightly"
      roleArn = "ptr://aws:IAM.Role/flow/arn"
      definition = #"{"StartAt":"%[2]s","States":{"%[2]s":{"Type":"Pass","End":true}}}"#
      tags { ["team"] = "data" }
    }
  }
  rules {
    new EventBridge.Rule {
      name = "nightly"
      scheduleExpression = "%[3]s"
      %[4]s
    }
  }
}
`

// TestRulesAndWorkflows_AWS changes a schedule rule and a state machine in
// place, and checks changes made outside Picklr are drift that apply undoes.
func TestRulesAndWorkflows_AWS(t *testing.T) {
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
	eb, sf := eventbridge.NewFromConfig(cfg), sfn.NewFromConfig(cfg)
	rule := func() *eventbridge.DescribeRuleOutput {
		out, err := eb.DescribeRule(ctx, &eventbridge.DescribeRuleInput{Name: aws.String("nightly")})
		require.NoError(t, err)
		return out
	}
	machine := func() *sfn.DescribeStateMachineOutput {
		list, err := sf.ListStateMachines(ctx, &sfn.ListStateMachinesInput{})
		require.NoError(t, err)
		require.Len(t, list.StateMachines, 1)
		out, err := sf.DescribeStateMachine(ctx, &sfn.DescribeStateMachineInput{StateMachineArn: list.StateMachines[0].StateMachineArn})
		require.NoError(t, err)
		return out
	}

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(rulesWorkflowsConfig, endpoint, "Start", "rate(1 day)", ""))
	mustRun(t, dir, "apply", "--auto-approve")
	t.Cleanup(func() { _, _ = run(t, dir, "destroy", "--auto-approve") })
	arn := aws.ToString(machine().StateMachineArn)
	assert.Equal(t, ebtypes.RuleStateEnabled, rule().State)
	out := mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	assert.NotContains(t, out, "ERROR")

	// The definition, schedule, description and state change in place.
	writeConfig(t, dir, fmt.Sprintf(rulesWorkflowsConfig, endpoint, "Begin", "cron(0 3 * * ? *)", `description = "nightly run"
      state = "DISABLED"`))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "aws:StepFunctions.StateMachine.nightly will be updated in-place")
	assert.Contains(t, out, "aws:EventBridge.Rule.nightly will be updated in-place")
	assert.NotContains(t, out, "will be replaced")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 2 changed, 0 destroyed")
	m := machine()
	assert.Equal(t, arn, aws.ToString(m.StateMachineArn))
	assert.Contains(t, aws.ToString(m.Definition), "Begin")
	r := rule()
	assert.Equal(t, "cron(0 3 * * ? *)", aws.ToString(r.ScheduleExpression))
	assert.Equal(t, "nightly run", aws.ToString(r.Description))
	assert.Equal(t, ebtypes.RuleStateDisabled, r.State)
	out = mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// Changes made outside Picklr are drift, and apply undoes them.
	_, err = eb.EnableRule(ctx, &eventbridge.EnableRuleInput{Name: aws.String("nightly")})
	require.NoError(t, err)
	_, err = sf.UpdateStateMachine(ctx, &sfn.UpdateStateMachineInput{StateMachineArn: &arn,
		Definition: aws.String(`{"StartAt":"Other","States":{"Other":{"Type":"Pass","End":true}}}`)})
	require.NoError(t, err)
	out = mustRun(t, dir, "refresh")
	assert.Contains(t, out, "aws:EventBridge.Rule.nightly: DRIFTED")
	assert.Contains(t, out, "aws:StepFunctions.StateMachine.nightly: DRIFTED")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 2 changed, 0 destroyed")
	assert.Equal(t, ebtypes.RuleStateDisabled, rule().State)
	assert.Contains(t, aws.ToString(machine().Definition), "Begin")
}
