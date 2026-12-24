package aws

import (
	"context"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	elbv2 "github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	"github.com/aws/aws-sdk-go-v2/service/kms"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	sqstypes "github.com/aws/aws-sdk-go-v2/service/sqs/types"
)

// importOutputs looks up the outputs apply records on create, for an
// imported resource identified by key, so dependents can reference them.
var importOutputs = map[string]func(p *Provider, ctx context.Context, key string) (map[string]any, error){
	"aws:S3.Bucket": func(p *Provider, ctx context.Context, name string) (map[string]any, error) {
		return map[string]any{"name": name, "arn": "arn:aws:s3:::" + name}, nil
	},
	"aws:IAM.Role": func(p *Provider, ctx context.Context, name string) (map[string]any, error) {
		out, err := p.iamClient.GetRole(ctx, &iam.GetRoleInput{RoleName: aws.String(name)})
		if err != nil {
			return nil, err
		}
		return map[string]any{"name": name, "arn": aws.ToString(out.Role.Arn)}, nil
	},
	"aws:IAM.User": func(p *Provider, ctx context.Context, name string) (map[string]any, error) {
		out, err := p.iamClient.GetUser(ctx, &iam.GetUserInput{UserName: aws.String(name)})
		if err != nil {
			return nil, err
		}
		return map[string]any{"name": name, "arn": aws.ToString(out.User.Arn)}, nil
	},
	"aws:IAM.Group": func(p *Provider, ctx context.Context, name string) (map[string]any, error) {
		out, err := p.iamClient.GetGroup(ctx, &iam.GetGroupInput{GroupName: aws.String(name)})
		if err != nil {
			return nil, err
		}
		return map[string]any{"name": name, "arn": aws.ToString(out.Group.Arn)}, nil
	},
	"aws:IAM.Policy": func(p *Provider, ctx context.Context, arn string) (map[string]any, error) {
		out, err := p.iamClient.GetPolicy(ctx, &iam.GetPolicyInput{PolicyArn: aws.String(arn)})
		if err != nil {
			return nil, err
		}
		return map[string]any{"name": aws.ToString(out.Policy.PolicyName), "arn": arn}, nil
	},
	"aws:Lambda.Function": func(p *Provider, ctx context.Context, name string) (map[string]any, error) {
		out, err := p.lambdaClient.GetFunction(ctx, &lambda.GetFunctionInput{FunctionName: aws.String(name)})
		if err != nil {
			return nil, err
		}
		return map[string]any{"name": name, "arn": aws.ToString(out.Configuration.FunctionArn)}, nil
	},
	"aws:SQS.Queue": func(p *Provider, ctx context.Context, url string) (map[string]any, error) {
		out, err := p.sqsClient.GetQueueAttributes(ctx, &sqs.GetQueueAttributesInput{
			QueueUrl:       aws.String(url),
			AttributeNames: []sqstypes.QueueAttributeName{sqstypes.QueueAttributeNameQueueArn},
		})
		if err != nil {
			return nil, err
		}
		return map[string]any{"url": url, "arn": out.Attributes[string(sqstypes.QueueAttributeNameQueueArn)]}, nil
	},
	"aws:SecretsManager.Secret": func(p *Provider, ctx context.Context, arn string) (map[string]any, error) {
		out, err := p.secretsmanagerClient.DescribeSecret(ctx, &secretsmanager.DescribeSecretInput{SecretId: aws.String(arn)})
		if err != nil {
			return nil, err
		}
		return map[string]any{"arn": aws.ToString(out.ARN), "name": aws.ToString(out.Name)}, nil
	},
	"aws:ELBv2.TargetGroup": func(p *Provider, ctx context.Context, arn string) (map[string]any, error) {
		out, err := p.elbv2Client.DescribeTargetGroups(ctx, &elbv2.DescribeTargetGroupsInput{TargetGroupArns: []string{arn}})
		if err != nil {
			return nil, err
		}
		if len(out.TargetGroups) == 0 {
			return nil, fmt.Errorf("target group %s not found", arn)
		}
		return map[string]any{"name": aws.ToString(out.TargetGroups[0].TargetGroupName), "arn": arn}, nil
	},
	"aws:ELBv2.LoadBalancer": func(p *Provider, ctx context.Context, arn string) (map[string]any, error) {
		out, err := p.elbv2Client.DescribeLoadBalancers(ctx, &elbv2.DescribeLoadBalancersInput{LoadBalancerArns: []string{arn}})
		if err != nil {
			return nil, err
		}
		if len(out.LoadBalancers) == 0 {
			return nil, fmt.Errorf("load balancer %s not found", arn)
		}
		lb := out.LoadBalancers[0]
		return map[string]any{"name": aws.ToString(lb.LoadBalancerName), "arn": arn, "dns": aws.ToString(lb.DNSName)}, nil
	},
	"aws:KMS.Key": func(p *Provider, ctx context.Context, id string) (map[string]any, error) {
		out, err := p.kmsClient.DescribeKey(ctx, &kms.DescribeKeyInput{KeyId: aws.String(id)})
		if err != nil {
			return nil, err
		}
		return map[string]any{"key_id": aws.ToString(out.KeyMetadata.KeyId), "arn": aws.ToString(out.KeyMetadata.Arn)}, nil
	},
}
