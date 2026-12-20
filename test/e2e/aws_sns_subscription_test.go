package e2e

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/sns"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// subscriptionConfig is an SQS subscription to an SNS topic with a
// dead-letter queue: %[1]s is the emulator endpoint and %[2]s the
// subscription's settings.
const subscriptionConfig = `amends "picklr:/Config.pkl"
import "picklr:/aws/SNS.pkl"
import "picklr:/aws/SQS.pkl"

aws {
  region = "us-east-1"
  endpoint = "%[1]s"
  accessKey = "test"
  secretKey = "test"

  topics {
    new SNS.Topic { name = "orders" }
  }
  queues {
    new SQS.Queue { name = "billing"; queueName = "billing" }
    new SQS.Queue { name = "billing-dlq"; queueName = "billing-dlq" }
  }
  subscriptions {
    new SNS.Subscription {
      name = "billing"
      topicArn = "ptr://aws:SNS.Topic/orders/arn"
      protocol = "sqs"
      endpoint = "ptr://aws:SQS.Queue/billing/arn"
      %[2]s
    }
  }
}
`

// TestSNSSubscription_AWS sets a subscription's filter policy, raw delivery
// and redrive policy, changes them in place, and checks changes made outside
// Picklr are drift that apply undoes.
func TestSNSSubscription_AWS(t *testing.T) {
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
	snsc := sns.NewFromConfig(cfg)
	subscription := func() (string, map[string]string) {
		list, err := snsc.ListSubscriptions(ctx, &sns.ListSubscriptionsInput{})
		require.NoError(t, err)
		require.Len(t, list.Subscriptions, 1)
		arn := aws.ToString(list.Subscriptions[0].SubscriptionArn)
		out, err := snsc.GetSubscriptionAttributes(ctx, &sns.GetSubscriptionAttributesInput{SubscriptionArn: &arn})
		require.NoError(t, err)
		return arn, out.Attributes
	}

	dir := t.TempDir()
	writeConfig(t, dir, fmt.Sprintf(subscriptionConfig, endpoint, `filterPolicy = #"{"region":["eu"]}"#`))
	mustRun(t, dir, "apply", "--auto-approve")
	t.Cleanup(func() { _, _ = run(t, dir, "destroy", "--auto-approve") })
	arn, attrs := subscription()
	assert.JSONEq(t, `{"region":["eu"]}`, attrs["FilterPolicy"])
	out := mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	assert.NotContains(t, out, "ERROR")

	// The filter changes, raw delivery and a dead-letter queue are added in place.
	writeConfig(t, dir, fmt.Sprintf(subscriptionConfig, endpoint, `filterPolicy = #"{"region":["eu","us"]}"#
      rawMessageDelivery = true
      redrivePolicy = #"{"deadLetterTargetArn":"arn:aws:sqs:us-east-1:123456789012:billing-dlq"}"#`))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "aws:SNS.Subscription.billing will be updated in-place")
	assert.NotContains(t, out, "will be replaced")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	newARN, attrs := subscription()
	assert.Equal(t, arn, newARN)
	assert.JSONEq(t, `{"region":["eu","us"]}`, attrs["FilterPolicy"])
	assert.Equal(t, "true", attrs["RawMessageDelivery"])
	assert.Contains(t, attrs["RedrivePolicy"], "billing-dlq")
	out = mustRun(t, dir, "refresh")
	assert.NotContains(t, out, "DRIFTED")
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// Changes made outside Picklr are drift, and apply restores them.
	_, err = snsc.SetSubscriptionAttributes(ctx, &sns.SetSubscriptionAttributesInput{SubscriptionArn: &arn,
		AttributeName: aws.String("FilterPolicy"), AttributeValue: aws.String(`{"region":["ap"]}`)})
	require.NoError(t, err)
	_, err = snsc.SetSubscriptionAttributes(ctx, &sns.SetSubscriptionAttributesInput{SubscriptionArn: &arn,
		AttributeName: aws.String("RawMessageDelivery"), AttributeValue: aws.String("false")})
	require.NoError(t, err)
	out = mustRun(t, dir, "refresh")
	assert.Contains(t, out, "aws:SNS.Subscription.billing: DRIFTED")
	assert.Contains(t, out, "filter_policy")
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	_, attrs = subscription()
	assert.JSONEq(t, `{"region":["eu","us"]}`, attrs["FilterPolicy"])
	assert.Equal(t, "true", attrs["RawMessageDelivery"])

	// Removing the filter delivers everything again.
	writeConfig(t, dir, fmt.Sprintf(subscriptionConfig, endpoint, `rawMessageDelivery = true
      redrivePolicy = #"{"deadLetterTargetArn":"arn:aws:sqs:us-east-1:123456789012:billing-dlq"}"#`))
	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.Contains(t, out, "0 added, 1 changed, 0 destroyed")
	_, attrs = subscription()
	assert.Empty(t, attrs["FilterPolicy"])
}
