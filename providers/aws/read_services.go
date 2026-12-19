package aws

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/apigateway"
	"github.com/aws/aws-sdk-go-v2/service/apigatewayv2"
	"github.com/aws/aws-sdk-go-v2/service/appconfig"
	"github.com/aws/aws-sdk-go-v2/service/athena"
	"github.com/aws/aws-sdk-go-v2/service/autoscaling"
	"github.com/aws/aws-sdk-go-v2/service/cloudfront"
	"github.com/aws/aws-sdk-go-v2/service/cloudtrail"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatch"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs"
	"github.com/aws/aws-sdk-go-v2/service/codebuild"
	"github.com/aws/aws-sdk-go-v2/service/codecommit"
	"github.com/aws/aws-sdk-go-v2/service/codedeploy"
	"github.com/aws/aws-sdk-go-v2/service/codepipeline"
	"github.com/aws/aws-sdk-go-v2/service/cognitoidentity"
	"github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ecs"
	"github.com/aws/aws-sdk-go-v2/service/efs"
	"github.com/aws/aws-sdk-go-v2/service/eks"
	"github.com/aws/aws-sdk-go-v2/service/elasticache"
	"github.com/aws/aws-sdk-go-v2/service/eventbridge"
	"github.com/aws/aws-sdk-go-v2/service/globalaccelerator"
	"github.com/aws/aws-sdk-go-v2/service/glue"
	"github.com/aws/aws-sdk-go-v2/service/kafka"
	"github.com/aws/aws-sdk-go-v2/service/kinesis"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/opensearch"
	"github.com/aws/aws-sdk-go-v2/service/rds"
	"github.com/aws/aws-sdk-go-v2/service/redshift"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"
	"github.com/aws/aws-sdk-go-v2/service/sesv2"
	"github.com/aws/aws-sdk-go-v2/service/sfn"
	"github.com/aws/aws-sdk-go-v2/service/sns"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	"github.com/aws/aws-sdk-go-v2/service/wafv2"
	wafv2types "github.com/aws/aws-sdk-go-v2/service/wafv2/types"
	"github.com/aws/aws-sdk-go-v2/service/xray"
	"github.com/aws/smithy-go"

	autoscalingtypes "github.com/aws/aws-sdk-go-v2/service/autoscaling/types"
	cloudwatchlogstypes "github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs/types"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	ecstypes "github.com/aws/aws-sdk-go-v2/service/ecs/types"
	efstypes "github.com/aws/aws-sdk-go-v2/service/efs/types"
	elasticachetypes "github.com/aws/aws-sdk-go-v2/service/elasticache/types"
	rdstypes "github.com/aws/aws-sdk-go-v2/service/rds/types"
	redshifttypes "github.com/aws/aws-sdk-go-v2/service/redshift/types"
)

// gone reports whether a status string names a deleted or deleting resource.
func gone(status string) bool {
	s := strings.ToLower(strings.ReplaceAll(status, "_", "-"))
	return s == "deleted" || s == "deleting" || s == "delete-in-progress" || s == "inactive" ||
		s == "delete-failed" || strings.HasPrefix(s, "delete in progress")
}

// anyAlive reports whether any item satisfies alive; nil alive means any.
func anyAlive[T any](items []T, alive func(T) bool) bool {
	for _, it := range items {
		if alive == nil || alive(it) {
			return true
		}
	}
	return false
}

// Existence checks for compute, data, integration and edge services.
func init() {
	for typ, check := range map[string]existenceCheck{
		// API Gateway
		"aws:APIGateway.RestApi": {"id", func(p *Provider, ctx context.Context, id string) (bool, error) {
			_, err := p.apigatewayClient.GetRestApi(ctx, &apigateway.GetRestApiInput{RestApiId: &id})
			return found(err)
		}},
		"aws:APIGatewayV2.Api": {"apiId", func(p *Provider, ctx context.Context, id string) (bool, error) {
			_, err := p.apigatewayv2Client.GetApi(ctx, &apigatewayv2.GetApiInput{ApiId: &id})
			return found(err)
		}},
		"aws:APIGatewayV2.DomainName": {"domainName", func(p *Provider, ctx context.Context, name string) (bool, error) {
			_, err := p.apigatewayv2Client.GetDomainName(ctx, &apigatewayv2.GetDomainNameInput{DomainName: &name})
			return found(err)
		}},

		// AppConfig and Athena
		"aws:AppConfig.Application": {"id", func(p *Provider, ctx context.Context, id string) (bool, error) {
			_, err := p.appconfigClient.GetApplication(ctx, &appconfig.GetApplicationInput{ApplicationId: &id})
			return found(err)
		}},
		"aws:Athena.Workgroup": {"name", func(p *Provider, ctx context.Context, name string) (bool, error) {
			out, err := p.athenaClient.GetWorkGroup(ctx, &athena.GetWorkGroupInput{WorkGroup: &name})
			if ok, err := foundUnlessMessage(err, "InvalidRequestException", "not found"); !ok || err != nil {
				return ok, err
			}
			return out.WorkGroup != nil, nil
		}},
		"aws:Athena.NamedQuery": {"id", func(p *Provider, ctx context.Context, id string) (bool, error) {
			_, err := p.athenaClient.GetNamedQuery(ctx, &athena.GetNamedQueryInput{NamedQueryId: &id})
			return foundUnlessMessage(err, "InvalidRequestException", "not found")
		}},

		// Auto Scaling
		"aws:AutoScaling.AutoScalingGroup": {"name", func(p *Provider, ctx context.Context, name string) (bool, error) {
			out, err := p.autoscalingClient.DescribeAutoScalingGroups(ctx, &autoscaling.DescribeAutoScalingGroupsInput{AutoScalingGroupNames: []string{name}})
			if ok, err := found(err); !ok || err != nil {
				return ok, err
			}
			return anyAlive(out.AutoScalingGroups, func(g autoscalingGroup) bool { return !gone(aws.ToString(g.Status)) }), nil
		}},

		// CI/CD
		"aws:CodeBuild.Project": {"name", func(p *Provider, ctx context.Context, name string) (bool, error) {
			out, err := p.codebuildClient.BatchGetProjects(ctx, &codebuild.BatchGetProjectsInput{Names: []string{name}})
			if ok, err := found(err); !ok || err != nil {
				return ok, err
			}
			return len(out.Projects) > 0, nil
		}},
		"aws:CodePipeline.Pipeline": {"name", func(p *Provider, ctx context.Context, name string) (bool, error) {
			_, err := p.codepipelineClient.GetPipeline(ctx, &codepipeline.GetPipelineInput{Name: &name})
			return found(err)
		}},
		"aws:CodeDeploy.Application": {"application_name", func(p *Provider, ctx context.Context, name string) (bool, error) {
			_, err := p.codedeployClient.GetApplication(ctx, &codedeploy.GetApplicationInput{ApplicationName: &name})
			return found(err)
		}},
		"aws:CodeCommit.Repository": {"repository_name", func(p *Provider, ctx context.Context, name string) (bool, error) {
			_, err := p.codecommitClient.GetRepository(ctx, &codecommit.GetRepositoryInput{RepositoryName: &name})
			return found(err)
		}},

		// CloudFront and CloudTrail
		"aws:CloudFront.Distribution": {"id", func(p *Provider, ctx context.Context, id string) (bool, error) {
			_, err := p.cloudfrontClient.GetDistribution(ctx, &cloudfront.GetDistributionInput{Id: &id})
			return found(err)
		}},
		"aws:CloudTrail.Trail": {"name", func(p *Provider, ctx context.Context, name string) (bool, error) {
			_, err := p.cloudtrailClient.GetTrail(ctx, &cloudtrail.GetTrailInput{Name: &name})
			return found(err)
		}},

		// CloudWatch
		"aws:CloudWatch.Alarm": {"alarm_name", func(p *Provider, ctx context.Context, name string) (bool, error) {
			out, err := p.cloudwatchClient.DescribeAlarms(ctx, &cloudwatch.DescribeAlarmsInput{AlarmNames: []string{name}})
			if ok, err := found(err); !ok || err != nil {
				return ok, err
			}
			return len(out.MetricAlarms)+len(out.CompositeAlarms) > 0, nil
		}},
		"aws:CloudWatch.Dashboard": {"dashboard_name", func(p *Provider, ctx context.Context, name string) (bool, error) {
			_, err := p.cloudwatchClient.GetDashboard(ctx, &cloudwatch.GetDashboardInput{DashboardName: &name})
			return found(err)
		}},

		// Cognito
		"aws:Cognito.UserPool": {"userPoolId", func(p *Provider, ctx context.Context, id string) (bool, error) {
			_, err := p.cognitoIdpClient.DescribeUserPool(ctx, &cognitoidentityprovider.DescribeUserPoolInput{UserPoolId: &id})
			return found(err)
		}},
		"aws:Cognito.IdentityPool": {"identityPoolId", func(p *Provider, ctx context.Context, id string) (bool, error) {
			_, err := p.cognitoIdentityClient.DescribeIdentityPool(ctx, &cognitoidentity.DescribeIdentityPoolInput{IdentityPoolId: &id})
			return found(err)
		}},

		// Containers
		"aws:ECS.TaskDefinition": {"arn", func(p *Provider, ctx context.Context, arn string) (bool, error) {
			out, err := p.ecsClient.DescribeTaskDefinition(ctx, &ecs.DescribeTaskDefinitionInput{TaskDefinition: &arn})
			// ECS reports a missing task definition as a ClientException.
			if ok, err := foundUnlessMessage(err, "ClientException", "unable to describe task definition"); !ok || err != nil {
				return ok, err
			}
			return out.TaskDefinition != nil && !gone(string(out.TaskDefinition.Status)), nil
		}},
		"aws:EKS.Cluster": {"name", func(p *Provider, ctx context.Context, name string) (bool, error) {
			out, err := p.eksClient.DescribeCluster(ctx, &eks.DescribeClusterInput{Name: &name})
			if ok, err := found(err); !ok || err != nil {
				return ok, err
			}
			return out.Cluster != nil && !gone(string(out.Cluster.Status)), nil
		}},

		// EFS
		"aws:EFS.FileSystem": {"id", func(p *Provider, ctx context.Context, id string) (bool, error) {
			out, err := p.efsClient.DescribeFileSystems(ctx, &efs.DescribeFileSystemsInput{FileSystemId: &id})
			if ok, err := found(err); !ok || err != nil {
				return ok, err
			}
			return anyAlive(out.FileSystems, func(f efsFileSystem) bool { return !gone(string(f.LifeCycleState)) }), nil
		}},
		"aws:EFS.MountTarget": {"id", func(p *Provider, ctx context.Context, id string) (bool, error) {
			out, err := p.efsClient.DescribeMountTargets(ctx, &efs.DescribeMountTargetsInput{MountTargetId: &id})
			if ok, err := found(err); !ok || err != nil {
				return ok, err
			}
			return anyAlive(out.MountTargets, func(m efsMountTarget) bool { return !gone(string(m.LifeCycleState)) }), nil
		}},

		// ElastiCache
		"aws:ElastiCache.ReplicationGroup": {"replicationGroupId", func(p *Provider, ctx context.Context, id string) (bool, error) {
			out, err := p.elasticacheClient.DescribeReplicationGroups(ctx, &elasticache.DescribeReplicationGroupsInput{ReplicationGroupId: &id})
			if ok, err := found(err); !ok || err != nil {
				return ok, err
			}
			return anyAlive(out.ReplicationGroups, func(g cacheReplicationGroup) bool { return !gone(aws.ToString(g.Status)) }), nil
		}},
		"aws:ElastiCache.CacheCluster": {"clusterId", func(p *Provider, ctx context.Context, id string) (bool, error) {
			out, err := p.elasticacheClient.DescribeCacheClusters(ctx, &elasticache.DescribeCacheClustersInput{CacheClusterId: &id})
			if ok, err := found(err); !ok || err != nil {
				return ok, err
			}
			return anyAlive(out.CacheClusters, func(c cacheCluster) bool { return !gone(aws.ToString(c.CacheClusterStatus)) }), nil
		}},
		"aws:ElastiCache.SubnetGroup": {"subnetGroupName", func(p *Provider, ctx context.Context, name string) (bool, error) {
			out, err := p.elasticacheClient.DescribeCacheSubnetGroups(ctx, &elasticache.DescribeCacheSubnetGroupsInput{CacheSubnetGroupName: &name})
			if ok, err := found(err); !ok || err != nil {
				return ok, err
			}
			return len(out.CacheSubnetGroups) > 0, nil
		}},
		"aws:ElastiCache.ParameterGroup": {"parameterGroupName", func(p *Provider, ctx context.Context, name string) (bool, error) {
			out, err := p.elasticacheClient.DescribeCacheParameterGroups(ctx, &elasticache.DescribeCacheParameterGroupsInput{CacheParameterGroupName: &name})
			if ok, err := found(err); !ok || err != nil {
				return ok, err
			}
			return len(out.CacheParameterGroups) > 0, nil
		}},

		// EventBridge
		"aws:EventBridge.EventBus": {"name", func(p *Provider, ctx context.Context, name string) (bool, error) {
			_, err := p.eventbridgeClient.DescribeEventBus(ctx, &eventbridge.DescribeEventBusInput{Name: &name})
			return found(err)
		}},

		// Global Accelerator
		"aws:GlobalAccelerator.Accelerator": {"arn", func(p *Provider, ctx context.Context, arn string) (bool, error) {
			_, err := p.globalacceleratorClient.DescribeAccelerator(ctx, &globalaccelerator.DescribeAcceleratorInput{AcceleratorArn: &arn})
			return found(err)
		}},
		"aws:GlobalAccelerator.Listener": {"arn", func(p *Provider, ctx context.Context, arn string) (bool, error) {
			_, err := p.globalacceleratorClient.DescribeListener(ctx, &globalaccelerator.DescribeListenerInput{ListenerArn: &arn})
			return found(err)
		}},
		"aws:GlobalAccelerator.EndpointGroup": {"arn", func(p *Provider, ctx context.Context, arn string) (bool, error) {
			_, err := p.globalacceleratorClient.DescribeEndpointGroup(ctx, &globalaccelerator.DescribeEndpointGroupInput{EndpointGroupArn: &arn})
			return found(err)
		}},

		// Glue
		"aws:Glue.CatalogDatabase": {"name", func(p *Provider, ctx context.Context, name string) (bool, error) {
			_, err := p.glueClient.GetDatabase(ctx, &glue.GetDatabaseInput{Name: &name})
			return found(err)
		}},
		"aws:Glue.Crawler": {"name", func(p *Provider, ctx context.Context, name string) (bool, error) {
			_, err := p.glueClient.GetCrawler(ctx, &glue.GetCrawlerInput{Name: &name})
			return found(err)
		}},
		"aws:Glue.Job": {"name", func(p *Provider, ctx context.Context, name string) (bool, error) {
			_, err := p.glueClient.GetJob(ctx, &glue.GetJobInput{JobName: &name})
			return found(err)
		}},
		"aws:Glue.Trigger": {"name", func(p *Provider, ctx context.Context, name string) (bool, error) {
			_, err := p.glueClient.GetTrigger(ctx, &glue.GetTriggerInput{Name: &name})
			return found(err)
		}},

		// Streaming
		"aws:Kinesis.Stream": {"name", func(p *Provider, ctx context.Context, name string) (bool, error) {
			out, err := p.kinesisClient.DescribeStreamSummary(ctx, &kinesis.DescribeStreamSummaryInput{StreamName: &name})
			if ok, err := found(err); !ok || err != nil {
				return ok, err
			}
			return out.StreamDescriptionSummary != nil && !gone(string(out.StreamDescriptionSummary.StreamStatus)), nil
		}},
		"aws:MSK.Cluster": {"arn", func(p *Provider, ctx context.Context, arn string) (bool, error) {
			out, err := p.kafkaClient.DescribeClusterV2(ctx, &kafka.DescribeClusterV2Input{ClusterArn: &arn})
			if ok, err := found(err); !ok || err != nil {
				return ok, err
			}
			return out.ClusterInfo != nil && !gone(string(out.ClusterInfo.State)), nil
		}},

		// Lambda and SNS
		"aws:Lambda.Layer": {"arn", func(p *Provider, ctx context.Context, arn string) (bool, error) {
			// arn:aws:lambda:<region>:<account>:layer:<name>:<version>
			parts := strings.Split(arn, ":")
			if len(parts) < 8 {
				return true, nil
			}
			pages := lambda.NewListLayerVersionsPaginator(p.lambdaClient, &lambda.ListLayerVersionsInput{LayerName: aws.String(parts[6])})
			for pages.HasMorePages() {
				page, err := pages.NextPage(ctx)
				if ok, err := found(err); !ok || err != nil {
					return ok, err
				}
				for _, v := range page.LayerVersions {
					if aws.ToString(v.LayerVersionArn) == arn {
						return true, nil
					}
				}
			}
			return false, nil
		}},
		"aws:SNS.Subscription": {"arn", func(p *Provider, ctx context.Context, arn string) (bool, error) {
			if arn == "" || strings.EqualFold(arn, "pending confirmation") {
				return true, nil
			}
			_, err := p.snsClient.GetSubscriptionAttributes(ctx, &sns.GetSubscriptionAttributesInput{SubscriptionArn: &arn})
			return found(err)
		}},

		// OpenSearch
		"aws:OpenSearch.Domain": {"domain_name", func(p *Provider, ctx context.Context, name string) (bool, error) {
			out, err := p.opensearchClient.DescribeDomain(ctx, &opensearch.DescribeDomainInput{DomainName: &name})
			if ok, err := found(err); !ok || err != nil {
				return ok, err
			}
			return out.DomainStatus != nil && !aws.ToBool(out.DomainStatus.Deleted), nil
		}},

		// RDS and Redshift
		"aws:RDS.DBCluster": {"identifier", func(p *Provider, ctx context.Context, id string) (bool, error) {
			out, err := p.rdsClient.DescribeDBClusters(ctx, &rds.DescribeDBClustersInput{DBClusterIdentifier: &id})
			if ok, err := found(err); !ok || err != nil {
				return ok, err
			}
			return anyAlive(out.DBClusters, func(c rdsCluster) bool { return !gone(aws.ToString(c.Status)) }), nil
		}},
		"aws:RDS.DBSubnetGroup": {"name", func(p *Provider, ctx context.Context, name string) (bool, error) {
			out, err := p.rdsClient.DescribeDBSubnetGroups(ctx, &rds.DescribeDBSubnetGroupsInput{DBSubnetGroupName: &name})
			if ok, err := found(err); !ok || err != nil {
				return ok, err
			}
			return len(out.DBSubnetGroups) > 0, nil
		}},
		"aws:RDS.DBParameterGroup": {"name", func(p *Provider, ctx context.Context, name string) (bool, error) {
			out, err := p.rdsClient.DescribeDBParameterGroups(ctx, &rds.DescribeDBParameterGroupsInput{DBParameterGroupName: &name})
			if ok, err := found(err); !ok || err != nil {
				return ok, err
			}
			return len(out.DBParameterGroups) > 0, nil
		}},
		"aws:Redshift.Cluster": {"identifier", func(p *Provider, ctx context.Context, id string) (bool, error) {
			out, err := p.redshiftClient.DescribeClusters(ctx, &redshift.DescribeClustersInput{ClusterIdentifier: &id})
			if ok, err := found(err); !ok || err != nil {
				return ok, err
			}
			return anyAlive(out.Clusters, func(c redshiftCluster) bool { return !gone(aws.ToString(c.ClusterStatus)) }), nil
		}},
		"aws:Redshift.SubnetGroup": {"name", func(p *Provider, ctx context.Context, name string) (bool, error) {
			out, err := p.redshiftClient.DescribeClusterSubnetGroups(ctx, &redshift.DescribeClusterSubnetGroupsInput{ClusterSubnetGroupName: &name})
			if ok, err := found(err); !ok || err != nil {
				return ok, err
			}
			return len(out.ClusterSubnetGroups) > 0, nil
		}},

		// S3 bucket sub-resources
		"aws:S3.BucketPolicy": {"bucket", func(p *Provider, ctx context.Context, bucket string) (bool, error) {
			_, err := p.s3Client.GetBucketPolicy(ctx, &s3.GetBucketPolicyInput{Bucket: &bucket})
			return found(err)
		}},
		"aws:S3.BucketLifecycle": {"bucket", func(p *Provider, ctx context.Context, bucket string) (bool, error) {
			_, err := p.s3Client.GetBucketLifecycleConfiguration(ctx, &s3.GetBucketLifecycleConfigurationInput{Bucket: &bucket})
			return found(err)
		}},
		"aws:S3.BucketNotification": {"bucket", func(p *Provider, ctx context.Context, bucket string) (bool, error) {
			out, err := p.s3Client.GetBucketNotificationConfiguration(ctx, &s3.GetBucketNotificationConfigurationInput{Bucket: &bucket})
			if ok, err := found(err); !ok || err != nil {
				return ok, err
			}
			return len(out.TopicConfigurations)+len(out.QueueConfigurations)+len(out.LambdaFunctionConfigurations) > 0 ||
				out.EventBridgeConfiguration != nil, nil
		}},

		// Secrets Manager, SES, SSM, Step Functions
		"aws:SecretsManager.SecretPolicy": {"secretId", func(p *Provider, ctx context.Context, id string) (bool, error) {
			out, err := p.secretsmanagerClient.GetResourcePolicy(ctx, &secretsmanager.GetResourcePolicyInput{SecretId: &id})
			if ok, err := found(err); !ok || err != nil {
				return ok, err
			}
			return aws.ToString(out.ResourcePolicy) != "", nil
		}},
		"aws:SES.EmailIdentity": {"emailIdentity", func(p *Provider, ctx context.Context, id string) (bool, error) {
			_, err := p.sesv2Client.GetEmailIdentity(ctx, &sesv2.GetEmailIdentityInput{EmailIdentity: &id})
			return found(err)
		}},
		"aws:SES.ConfigurationSet": {"configurationSetName", func(p *Provider, ctx context.Context, name string) (bool, error) {
			_, err := p.sesv2Client.GetConfigurationSet(ctx, &sesv2.GetConfigurationSetInput{ConfigurationSetName: &name})
			return found(err)
		}},
		"aws:SSM.Parameter": {"name", func(p *Provider, ctx context.Context, name string) (bool, error) {
			_, err := p.ssmClient.GetParameter(ctx, &ssm.GetParameterInput{Name: &name})
			return found(err)
		}},
		"aws:StepFunctions.StateMachine": {"arn", func(p *Provider, ctx context.Context, arn string) (bool, error) {
			out, err := p.sfnClient.DescribeStateMachine(ctx, &sfn.DescribeStateMachineInput{StateMachineArn: &arn})
			if ok, err := found(err); !ok || err != nil {
				return ok, err
			}
			return !gone(string(out.Status)), nil
		}},

		// Site-to-site VPN
		"aws:VPN.VpnGateway": {"vpnGatewayId", func(p *Provider, ctx context.Context, id string) (bool, error) {
			out, err := p.ec2Client.DescribeVpnGateways(ctx, &ec2.DescribeVpnGatewaysInput{VpnGatewayIds: []string{id}})
			if ok, err := found(err); !ok || err != nil {
				return ok, err
			}
			return anyAlive(out.VpnGateways, func(g vpnGateway) bool { return !gone(string(g.State)) }), nil
		}},
		"aws:VPN.CustomerGateway": {"customerGatewayId", func(p *Provider, ctx context.Context, id string) (bool, error) {
			out, err := p.ec2Client.DescribeCustomerGateways(ctx, &ec2.DescribeCustomerGatewaysInput{CustomerGatewayIds: []string{id}})
			if ok, err := found(err); !ok || err != nil {
				return ok, err
			}
			return anyAlive(out.CustomerGateways, func(g customerGateway) bool { return !gone(aws.ToString(g.State)) }), nil
		}},
		"aws:VPN.VpnConnection": {"vpnConnectionId", func(p *Provider, ctx context.Context, id string) (bool, error) {
			out, err := p.ec2Client.DescribeVpnConnections(ctx, &ec2.DescribeVpnConnectionsInput{VpnConnectionIds: []string{id}})
			if ok, err := found(err); !ok || err != nil {
				return ok, err
			}
			return anyAlive(out.VpnConnections, func(c vpnConnection) bool { return !gone(string(c.State)) }), nil
		}},

		// X-Ray
		"aws:XRay.Group": {"arn", func(p *Provider, ctx context.Context, arn string) (bool, error) {
			_, err := p.xrayClient.GetGroup(ctx, &xray.GetGroupInput{GroupARN: &arn})
			return found(err)
		}},
		"aws:XRay.SamplingRule": {"name", func(p *Provider, ctx context.Context, name string) (bool, error) {
			pages := xray.NewGetSamplingRulesPaginator(p.xrayClient, &xray.GetSamplingRulesInput{})
			for pages.HasMorePages() {
				page, err := pages.NextPage(ctx)
				if err != nil {
					return false, err
				}
				for _, r := range page.SamplingRuleRecords {
					if r.SamplingRule != nil && aws.ToString(r.SamplingRule.RuleName) == name {
						return true, nil
					}
				}
			}
			return false, nil
		}},
	} {
		existenceChecks[typ] = check
	}

	for typ, check := range map[string]lookupCheck{
		"aws:APIGateway.ApiResource": {"id", func(p *Provider, ctx context.Context, s stateAttrs) (bool, error) {
			_, err := p.apigatewayClient.GetResource(ctx, &apigateway.GetResourceInput{RestApiId: aws.String(s.get("rest_api_id")), ResourceId: aws.String(s.get("id"))})
			return found(err)
		}},
		"aws:APIGateway.Method": {"http_method", func(p *Provider, ctx context.Context, s stateAttrs) (bool, error) {
			_, err := p.apigatewayClient.GetMethod(ctx, &apigateway.GetMethodInput{
				RestApiId: aws.String(s.get("rest_api_id")), ResourceId: aws.String(s.get("resource_id")), HttpMethod: aws.String(s.get("http_method")),
			})
			return found(err)
		}},
		"aws:APIGateway.Integration": {"http_method", func(p *Provider, ctx context.Context, s stateAttrs) (bool, error) {
			_, err := p.apigatewayClient.GetIntegration(ctx, &apigateway.GetIntegrationInput{
				RestApiId: aws.String(s.get("rest_api_id")), ResourceId: aws.String(s.get("resource_id")), HttpMethod: aws.String(s.get("http_method")),
			})
			return found(err)
		}},
		"aws:APIGateway.Deployment": {"id", func(p *Provider, ctx context.Context, s stateAttrs) (bool, error) {
			_, err := p.apigatewayClient.GetDeployment(ctx, &apigateway.GetDeploymentInput{RestApiId: aws.String(s.get("rest_api_id")), DeploymentId: aws.String(s.get("id"))})
			return found(err)
		}},
		"aws:APIGatewayV2.Stage": {"stageName", func(p *Provider, ctx context.Context, s stateAttrs) (bool, error) {
			_, err := p.apigatewayv2Client.GetStage(ctx, &apigatewayv2.GetStageInput{ApiId: aws.String(s.get("apiId")), StageName: aws.String(s.get("stageName"))})
			return found(err)
		}},
		"aws:APIGatewayV2.Route": {"routeId", func(p *Provider, ctx context.Context, s stateAttrs) (bool, error) {
			_, err := p.apigatewayv2Client.GetRoute(ctx, &apigatewayv2.GetRouteInput{ApiId: aws.String(s.get("apiId")), RouteId: aws.String(s.get("routeId"))})
			return found(err)
		}},
		"aws:APIGatewayV2.Integration": {"integrationId", func(p *Provider, ctx context.Context, s stateAttrs) (bool, error) {
			_, err := p.apigatewayv2Client.GetIntegration(ctx, &apigatewayv2.GetIntegrationInput{ApiId: aws.String(s.get("apiId")), IntegrationId: aws.String(s.get("integrationId"))})
			return found(err)
		}},
		"aws:AppConfig.Environment": {"id", func(p *Provider, ctx context.Context, s stateAttrs) (bool, error) {
			_, err := p.appconfigClient.GetEnvironment(ctx, &appconfig.GetEnvironmentInput{ApplicationId: aws.String(s.get("application_id")), EnvironmentId: aws.String(s.get("id"))})
			return found(err)
		}},
		"aws:AppConfig.ConfigurationProfile": {"id", func(p *Provider, ctx context.Context, s stateAttrs) (bool, error) {
			_, err := p.appconfigClient.GetConfigurationProfile(ctx, &appconfig.GetConfigurationProfileInput{ApplicationId: aws.String(s.get("application_id")), ConfigurationProfileId: aws.String(s.get("id"))})
			return found(err)
		}},
		"aws:CodeDeploy.DeploymentGroup": {"deployment_group_name", func(p *Provider, ctx context.Context, s stateAttrs) (bool, error) {
			_, err := p.codedeployClient.GetDeploymentGroup(ctx, &codedeploy.GetDeploymentGroupInput{
				ApplicationName: aws.String(s.get("application_name")), DeploymentGroupName: aws.String(s.get("deployment_group_name")),
			})
			return found(err)
		}},
		"aws:CloudWatch.LogStream": {"log_stream_name", func(p *Provider, ctx context.Context, s stateAttrs) (bool, error) {
			name := s.get("log_stream_name")
			out, err := p.cloudwatchlogsClient.DescribeLogStreams(ctx, &cloudwatchlogs.DescribeLogStreamsInput{
				LogGroupName: aws.String(s.get("log_group_name")), LogStreamNamePrefix: &name,
			})
			if ok, err := found(err); !ok || err != nil {
				return ok, err
			}
			return anyAlive(out.LogStreams, func(l logStream) bool { return aws.ToString(l.LogStreamName) == name }), nil
		}},
		"aws:Cognito.UserPoolClient": {"clientId", func(p *Provider, ctx context.Context, s stateAttrs) (bool, error) {
			_, err := p.cognitoIdpClient.DescribeUserPoolClient(ctx, &cognitoidentityprovider.DescribeUserPoolClientInput{
				UserPoolId: aws.String(s.get("userPoolId")), ClientId: aws.String(s.get("clientId")),
			})
			return found(err)
		}},
		"aws:ECS.Service": {"arn", func(p *Provider, ctx context.Context, s stateAttrs) (bool, error) {
			out, err := p.ecsClient.DescribeServices(ctx, &ecs.DescribeServicesInput{Cluster: aws.String(s.get("cluster")), Services: []string{s.get("arn")}})
			if ok, err := found(err); !ok || err != nil {
				return ok, err
			}
			return anyAlive(out.Services, func(svc ecsService) bool { return !gone(aws.ToString(svc.Status)) }), nil
		}},
		"aws:EKS.NodeGroup": {"nodeGroupName", func(p *Provider, ctx context.Context, s stateAttrs) (bool, error) {
			out, err := p.eksClient.DescribeNodegroup(ctx, &eks.DescribeNodegroupInput{ClusterName: aws.String(s.get("clusterName")), NodegroupName: aws.String(s.get("nodeGroupName"))})
			if ok, err := found(err); !ok || err != nil {
				return ok, err
			}
			return out.Nodegroup != nil && !gone(string(out.Nodegroup.Status)), nil
		}},
		"aws:EKS.FargateProfile": {"fargateProfileName", func(p *Provider, ctx context.Context, s stateAttrs) (bool, error) {
			out, err := p.eksClient.DescribeFargateProfile(ctx, &eks.DescribeFargateProfileInput{ClusterName: aws.String(s.get("clusterName")), FargateProfileName: aws.String(s.get("fargateProfileName"))})
			if ok, err := found(err); !ok || err != nil {
				return ok, err
			}
			return out.FargateProfile != nil && !gone(string(out.FargateProfile.Status)), nil
		}},
		"aws:EKS.Addon": {"addonName", func(p *Provider, ctx context.Context, s stateAttrs) (bool, error) {
			out, err := p.eksClient.DescribeAddon(ctx, &eks.DescribeAddonInput{ClusterName: aws.String(s.get("clusterName")), AddonName: aws.String(s.get("addonName"))})
			if ok, err := found(err); !ok || err != nil {
				return ok, err
			}
			return out.Addon != nil && !gone(string(out.Addon.Status)), nil
		}},
		"aws:EventBridge.Rule": {"name", func(p *Provider, ctx context.Context, s stateAttrs) (bool, error) {
			_, err := p.eventbridgeClient.DescribeRule(ctx, &eventbridge.DescribeRuleInput{Name: aws.String(s.get("name")), EventBusName: ruleBus(s.get("arn"))})
			return found(err)
		}},
		"aws:EventBridge.Target": {"rule", func(p *Provider, ctx context.Context, s stateAttrs) (bool, error) {
			var bus *string
			if b := s.get("event_bus_name"); b != "" {
				bus = &b
			}
			out, err := p.eventbridgeClient.ListTargetsByRule(ctx, &eventbridge.ListTargetsByRuleInput{Rule: aws.String(s.get("rule")), EventBusName: bus})
			if ok, err := found(err); !ok || err != nil {
				return ok, err
			}
			ids, _ := s["ids"].([]any)
			for _, t := range out.Targets {
				for _, id := range ids {
					if id == aws.ToString(t.Id) {
						return true, nil
					}
				}
			}
			return false, nil
		}},
		"aws:Lambda.Permission": {"statement_id", func(p *Provider, ctx context.Context, s stateAttrs) (bool, error) {
			out, err := p.lambdaClient.GetPolicy(ctx, &lambda.GetPolicyInput{FunctionName: aws.String(s.get("function_name"))})
			if ok, err := found(err); !ok || err != nil {
				return ok, err
			}
			var policy struct {
				Statement []struct {
					Sid string `json:"Sid"`
				} `json:"Statement"`
			}
			if err := json.Unmarshal([]byte(aws.ToString(out.Policy)), &policy); err != nil {
				return true, nil // Unreadable policy; keep the permission.
			}
			return anyAlive(policy.Statement, func(st struct {
				Sid string `json:"Sid"`
			}) bool {
				return st.Sid == s.get("statement_id")
			}), nil
		}},
		"aws:S3.BucketObject": {"key", func(p *Provider, ctx context.Context, s stateAttrs) (bool, error) {
			_, err := p.s3Client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: aws.String(s.get("bucket")), Key: aws.String(s.get("key"))})
			return found(err)
		}},
		"aws:WAFv2.WebACL": {"id", func(p *Provider, ctx context.Context, s stateAttrs) (bool, error) {
			_, err := p.wafv2Client.GetWebACL(ctx, &wafv2.GetWebACLInput{Id: aws.String(s.get("id")), Name: aws.String(s.get("name")), Scope: wafScope(s.get("arn"))})
			return found(err)
		}},
		"aws:WAFv2.IPSet": {"id", func(p *Provider, ctx context.Context, s stateAttrs) (bool, error) {
			_, err := p.wafv2Client.GetIPSet(ctx, &wafv2.GetIPSetInput{Id: aws.String(s.get("id")), Name: aws.String(s.get("name")), Scope: wafScope(s.get("arn"))})
			return found(err)
		}},
		"aws:WAFv2.RuleGroup": {"id", func(p *Provider, ctx context.Context, s stateAttrs) (bool, error) {
			_, err := p.wafv2Client.GetRuleGroup(ctx, &wafv2.GetRuleGroupInput{Id: aws.String(s.get("id")), Name: aws.String(s.get("name")), Scope: wafScope(s.get("arn"))})
			return found(err)
		}},
	} {
		lookupChecks[typ] = check
	}

	for _, code := range []string{
		"NotFoundException",
		"EntityNotFoundException",
		"PipelineNotFoundException",
		"ApplicationDoesNotExistException",
		"DeploymentGroupDoesNotExistException",
		"RepositoryDoesNotExistException",
		"NoSuchDistribution",
		"TrailNotFoundException",
		"ResourceNotFound",
		"FileSystemNotFound",
		"MountTargetNotFound",
		"ReplicationGroupNotFoundFault",
		"CacheClusterNotFound",
		"CacheSubnetGroupNotFoundFault",
		"CacheParameterGroupNotFound",
		"AcceleratorNotFoundException",
		"ListenerNotFoundException",
		"EndpointGroupNotFoundException",
		"DBClusterNotFoundFault",
		"DBSubnetGroupNotFoundFault",
		"DBParameterGroupNotFound",
		"ClusterNotFound",
		"ClusterNotFoundFault",
		"ClusterSubnetGroupNotFoundFault",
		"NoSuchBucketPolicy",
		"NoSuchLifecycleConfiguration",
		"NoSuchKey",
		"ParameterNotFound",
		"StateMachineDoesNotExist",
		"InvalidVpnGatewayID.NotFound",
		"InvalidCustomerGatewayID.NotFound",
		"InvalidVpnConnectionID.NotFound",
		"WAFNonexistentItemException",
		"ServiceNotFoundException",
	} {
		notFoundCodes[code] = true
	}
}

// foundUnlessMessage is found for services that report a missing resource
// with a generic error code: that code counts as "not found" only when its
// message says so.
func foundUnlessMessage(err error, code, message string) (bool, error) {
	var ae smithy.APIError
	if errors.As(err, &ae) && ae.ErrorCode() == code &&
		(strings.Contains(strings.ToLower(ae.ErrorMessage()), message) || strings.Contains(strings.ToLower(ae.ErrorMessage()), "does not exist")) {
		return false, nil
	}
	return found(err)
}

// ruleBus returns the event bus named in a rule ARN
// (arn:...:rule/<bus>/<name>), or nil for the default bus.
func ruleBus(arn string) *string {
	_, rest, ok := strings.Cut(arn, ":rule/")
	if !ok {
		return nil
	}
	if bus, _, ok := strings.Cut(rest, "/"); ok {
		return &bus
	}
	return nil
}

// wafScope derives a WAFv2 scope from an ARN (.../regional/... or .../global/...).
func wafScope(arn string) wafv2types.Scope {
	if strings.Contains(arn, ":global/") {
		return wafv2types.ScopeCloudfront
	}
	return wafv2types.ScopeRegional
}

// Element types of the describe outputs above.
type (
	autoscalingGroup      = autoscalingtypes.AutoScalingGroup
	efsFileSystem         = efstypes.FileSystemDescription
	efsMountTarget        = efstypes.MountTargetDescription
	cacheReplicationGroup = elasticachetypes.ReplicationGroup
	cacheCluster          = elasticachetypes.CacheCluster
	rdsCluster            = rdstypes.DBCluster
	redshiftCluster       = redshifttypes.Cluster
	vpnGateway            = ec2types.VpnGateway
	customerGateway       = ec2types.CustomerGateway
	vpnConnection         = ec2types.VpnConnection
	logStream             = cloudwatchlogstypes.LogStream
	ecsService            = ecstypes.Service
)
