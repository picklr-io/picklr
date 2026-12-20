package aws

import (
	"context"
	"errors"
	"slices"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/smithy-go"
)

// The bucket policy, lifecycle and notification updaters are their apply
// functions: each Put call replaces the whole configuration, so applying the
// desired one in place is the same call as creating it, without the gap a
// delete-then-create replacement leaves.

// readBucketPolicyInputs reads a bucket's live policy, keeping the recorded
// text when it is the same document. A deleted policy reads as empty.
func readBucketPolicyInputs(p *Provider, ctx context.Context, bucket string, _, inputs map[string]any) (map[string]any, error) {
	recorded, _ := inputs["policy"].(string)
	if hasReference(recorded) {
		return nil, nil
	}
	out, err := p.s3Client.GetBucketPolicy(ctx, &s3.GetBucketPolicyInput{Bucket: &bucket})
	live := ""
	switch {
	case err == nil:
		live = aws.ToString(out.Policy)
	case isAPIError(err, "NoSuchBucketPolicy"):
	default:
		if ok, ferr := found(err); !ok && ferr == nil {
			return nil, nil
		}
		return nil, err
	}
	if sameJSON(live, recorded) {
		live = recorded
	}
	return map[string]any{"policy": live}, nil
}

// readBucketLifecycleInputs reads a bucket's live lifecycle rules in the
// shape the configuration records them.
func readBucketLifecycleInputs(p *Provider, ctx context.Context, bucket string, _, inputs map[string]any) (map[string]any, error) {
	out, err := p.s3Client.GetBucketLifecycleConfiguration(ctx, &s3.GetBucketLifecycleConfigurationInput{Bucket: &bucket})
	var rules []any
	switch {
	case err == nil:
		for _, r := range out.Rules {
			var expiration any
			if r.Expiration != nil && r.Expiration.Days != nil {
				expiration = map[string]any{"days": aws.ToInt32(r.Expiration.Days)}
			}
			rules = append(rules, map[string]any{
				"id":         aws.ToString(r.ID),
				"status":     string(r.Status),
				"expiration": expiration,
			})
		}
	case isAPIError(err, "NoSuchLifecycleConfiguration"):
	default:
		if ok, ferr := found(err); !ok && ferr == nil {
			return nil, nil
		}
		return nil, err
	}
	if rules == nil {
		rules = []any{}
	}
	return map[string]any{"rules": rules}, nil
}

// readBucketNotificationInputs reads a bucket's live Lambda notifications.
// Function ARNs given as references can't be compared, so those
// configurations aren't read.
func readBucketNotificationInputs(p *Provider, ctx context.Context, bucket string, _, inputs map[string]any) (map[string]any, error) {
	recorded := inputs["lambda_function_configurations"]
	if hasReference(recorded) {
		return nil, nil
	}
	out, err := p.s3Client.GetBucketNotificationConfiguration(ctx, &s3.GetBucketNotificationConfigurationInput{Bucket: &bucket})
	if err != nil {
		if ok, ferr := found(err); !ok && ferr == nil {
			return nil, nil
		}
		return nil, err
	}
	recList, _ := recorded.([]any)
	if len(out.LambdaFunctionConfigurations) == 0 && len(recList) == 0 {
		return map[string]any{"lambda_function_configurations": recorded}, nil
	}
	live := make([]any, 0, len(out.LambdaFunctionConfigurations))
	for i, c := range out.LambdaFunctionConfigurations {
		events := make([]string, len(c.Events))
		for j, e := range c.Events {
			events[j] = string(e)
		}
		slices.Sort(events)
		var recEvents any
		if i < len(recList) {
			if m, ok := recList[i].(map[string]any); ok {
				recEvents = m["events"]
			}
		}
		live = append(live, map[string]any{
			"lambdaFunctionArn": aws.ToString(c.LambdaFunctionArn),
			"events":            liveList(events, recEvents),
		})
	}
	return map[string]any{"lambda_function_configurations": live}, nil
}

// isAPIError reports whether err is an AWS API error with the given code.
func isAPIError(err error, code string) bool {
	var ae smithy.APIError
	return errors.As(err, &ae) && ae.ErrorCode() == code
}
