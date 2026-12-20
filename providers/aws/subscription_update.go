package aws

import (
	"context"
	"fmt"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sns"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

// updateSubscription changes a subscription's delivery settings with
// SetSubscriptionAttributes. An emptied filter or redrive policy is removed by
// setting it to an empty value.
func (p *Provider) updateSubscription(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired SubscriptionConfig
	var state SubscriptionState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	if !subscriptionConfirmed(state.ARN) {
		return nil, fmt.Errorf("subscription to %s is pending confirmation; its settings can change once it is confirmed", desired.Endpoint)
	}
	set := func(name, value string) error {
		_, err := p.snsClient.SetSubscriptionAttributes(ctx, &sns.SetSubscriptionAttributesInput{
			SubscriptionArn: &state.ARN, AttributeName: aws.String(name), AttributeValue: aws.String(value),
		})
		if err != nil {
			return fmt.Errorf("failed to set subscription %s: %w", name, err)
		}
		return nil
	}
	// The scope goes first: a body-scoped policy is invalid under the
	// attribute scope and vice versa.
	if prior.FilterPolicyScope != desired.FilterPolicyScope && desired.FilterPolicyScope != "" {
		if err := set("FilterPolicyScope", desired.FilterPolicyScope); err != nil {
			return nil, err
		}
	}
	if !sameJSON(prior.FilterPolicy, desired.FilterPolicy) {
		if err := set("FilterPolicy", desired.FilterPolicy); err != nil {
			return nil, err
		}
	}
	if prior.RawMessageDelivery != desired.RawMessageDelivery {
		if err := set("RawMessageDelivery", fmt.Sprint(desired.RawMessageDelivery)); err != nil {
			return nil, err
		}
	}
	if !sameJSON(prior.RedrivePolicy, desired.RedrivePolicy) {
		if err := set("RedrivePolicy", desired.RedrivePolicy); err != nil {
			return nil, err
		}
	}
	return unchanged(req)
}

// subscriptionConfirmed reports whether arn names a subscription rather than
// SNS's "pending confirmation" placeholder.
func subscriptionConfirmed(arn string) bool {
	return arn != "" && !strings.EqualFold(arn, "pending confirmation")
}

// readSubscriptionInputs reads a subscription's live delivery settings,
// keeping the recorded spelling of JSON policies that mean the same thing.
// Policies the configuration doesn't set, or that reference another
// resource, aren't compared.
func readSubscriptionInputs(p *Provider, ctx context.Context, arn string, _, inputs map[string]any) (map[string]any, error) {
	if !subscriptionConfirmed(arn) {
		return nil, nil
	}
	out, err := p.snsClient.GetSubscriptionAttributes(ctx, &sns.GetSubscriptionAttributesInput{SubscriptionArn: &arn})
	if err != nil {
		if ok, ferr := found(err); !ok && ferr == nil {
			return nil, nil
		}
		return nil, err
	}
	attrs := out.Attributes
	live := map[string]any{"raw_message_delivery": attrs["RawMessageDelivery"] == "true"}
	policy := func(key, attr string) {
		recorded, _ := inputs[key].(string)
		if recorded == "" || strings.Contains(recorded, "ptr://") {
			return
		}
		v := attrs[attr]
		switch {
		case sameJSON(v, recorded):
			live[key] = recorded
		default:
			live[key] = v
		}
	}
	policy("filter_policy", "FilterPolicy")
	policy("redrive_policy", "RedrivePolicy")
	if scope, _ := inputs["filter_policy_scope"].(string); scope != "" {
		live["filter_policy_scope"] = attrs["FilterPolicyScope"]
	}
	return live, nil
}
