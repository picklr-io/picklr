package aws

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	"github.com/aws/smithy-go/middleware"

	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/acm"
	"github.com/aws/aws-sdk-go-v2/service/apigateway"
	"github.com/aws/aws-sdk-go-v2/service/appconfig"
	"github.com/aws/aws-sdk-go-v2/service/athena"
	"github.com/aws/aws-sdk-go-v2/service/autoscaling"
	"github.com/aws/aws-sdk-go-v2/service/codebuild"
	"github.com/aws/aws-sdk-go-v2/service/codecommit"
	"github.com/aws/aws-sdk-go-v2/service/codedeploy"
	"github.com/aws/aws-sdk-go-v2/service/codepipeline"
	"github.com/aws/aws-sdk-go-v2/service/efs"
	"github.com/aws/aws-sdk-go-v2/service/eventbridge"
	"github.com/aws/aws-sdk-go-v2/service/globalaccelerator"
	"github.com/aws/aws-sdk-go-v2/service/glue"
	"github.com/aws/aws-sdk-go-v2/service/kafka"
	"github.com/aws/aws-sdk-go-v2/service/kinesis"
	"github.com/aws/aws-sdk-go-v2/service/opensearch"
	"github.com/aws/aws-sdk-go-v2/service/redshift"
	"github.com/aws/aws-sdk-go-v2/service/sfn"
	"github.com/aws/aws-sdk-go-v2/service/xray"

	"github.com/aws/aws-sdk-go-v2/service/apigatewayv2"
	"github.com/aws/aws-sdk-go-v2/service/cloudtrail"
	"github.com/aws/aws-sdk-go-v2/service/cognitoidentity"
	"github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider"
	"github.com/aws/aws-sdk-go-v2/service/eks"
	"github.com/aws/aws-sdk-go-v2/service/elasticache"
	"github.com/aws/aws-sdk-go-v2/service/sesv2"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	"github.com/aws/aws-sdk-go-v2/service/wafv2"

	"github.com/aws/aws-sdk-go-v2/service/cloudfront"

	"github.com/aws/aws-sdk-go-v2/service/cloudwatch"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ecr"
	"github.com/aws/aws-sdk-go-v2/service/ecs"
	"github.com/aws/aws-sdk-go-v2/service/elasticloadbalancingv2"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	"github.com/aws/aws-sdk-go-v2/service/kms"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/rds"
	"github.com/aws/aws-sdk-go-v2/service/route53"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"
	"github.com/aws/aws-sdk-go-v2/service/sns"

	"github.com/aws/aws-sdk-go-v2/service/sqs"
	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

type Provider struct {
	pb.UnimplementedProviderServer

	// Settings from Configure; empty values mean the SDK default chain.
	region                string
	profile               string
	endpoint              string
	accessKey             string
	secretKey             string
	sharedCredentialsFile string
	// clientsReady is set once clients are built for the current region/profile.
	clientsReady            bool
	s3Client                *s3.Client
	ec2Client               *ec2.Client
	iamClient               *iam.Client
	lambdaClient            *lambda.Client
	dynamodbClient          *dynamodb.Client
	rdsClient               *rds.Client
	sqsClient               *sqs.Client
	snsClient               *sns.Client
	ecrClient               *ecr.Client
	ecsClient               *ecs.Client
	elbv2Client             *elasticloadbalancingv2.Client
	route53Client           *route53.Client
	apigatewayClient        *apigateway.Client
	autoscalingClient       *autoscaling.Client
	acmClient               *acm.Client
	cloudfrontClient        *cloudfront.Client
	eventbridgeClient       *eventbridge.Client
	efsClient               *efs.Client
	xrayClient              *xray.Client
	globalacceleratorClient *globalaccelerator.Client
	kinesisClient           *kinesis.Client
	kafkaClient             *kafka.Client
	sfnClient               *sfn.Client
	athenaClient            *athena.Client
	glueClient              *glue.Client
	redshiftClient          *redshift.Client
	opensearchClient        *opensearch.Client
	appconfigClient         *appconfig.Client

	cloudwatchClient     *cloudwatch.Client
	cloudwatchlogsClient *cloudwatchlogs.Client
	kmsClient            *kms.Client

	secretsmanagerClient *secretsmanager.Client
	codebuildClient      *codebuild.Client
	codecommitClient     *codecommit.Client
	codedeployClient     *codedeploy.Client
	codepipelineClient   *codepipeline.Client

	eksClient             *eks.Client
	elasticacheClient     *elasticache.Client
	apigatewayv2Client    *apigatewayv2.Client
	cognitoIdpClient      *cognitoidentityprovider.Client
	cognitoIdentityClient *cognitoidentity.Client
	ssmClient             *ssm.Client
	wafv2Client           *wafv2.Client
	sesv2Client           *sesv2.Client
	cloudtrailClient      *cloudtrail.Client
	stsClient             *sts.Client

	// accountID caches the caller's account, for building ARNs.
	accountID string
}

func New() *Provider {
	return &Provider{}
}

func (p *Provider) ensureClient(ctx context.Context) error {
	if p.clientsReady {
		return nil
	}

	var opts []func(*config.LoadOptions) error
	opts = append(opts, config.WithAPIOptions([]func(*middleware.Stack) error{logAPICalls}))
	if p.region != "" {
		opts = append(opts, config.WithRegion(p.region))
	}
	if p.profile != "" {
		opts = append(opts, config.WithSharedConfigProfile(p.profile))
	}
	if p.sharedCredentialsFile != "" {
		opts = append(opts, config.WithSharedCredentialsFiles([]string{p.sharedCredentialsFile}))
	}
	if p.accessKey != "" && p.secretKey != "" {
		opts = append(opts, config.WithCredentialsProvider(
			credentials.NewStaticCredentialsProvider(p.accessKey, p.secretKey, "")))
	}
	if p.endpoint != "" {
		opts = append(opts, config.WithBaseEndpoint(p.endpoint))
	}
	cfg, err := config.LoadDefaultConfig(ctx, opts...)
	if err != nil {
		return fmt.Errorf("unable to load AWS SDK config: %w", err)
	}
	if cfg.Region == "" {
		// Nothing configured anywhere (config, AWS_REGION, shared config).
		cfg.Region = defaultRegion
	}
	p.region = cfg.Region

	p.s3Client = s3.NewFromConfig(cfg, func(o *s3.Options) {
		// Emulators (LocalStack, moto) and most custom endpoints need path-style
		// bucket addressing.
		if p.endpoint != "" || cfg.BaseEndpoint != nil {
			o.UsePathStyle = true
		}
	})
	p.ec2Client = ec2.NewFromConfig(cfg)
	p.stsClient = sts.NewFromConfig(cfg)
	p.accountID = ""
	p.iamClient = iam.NewFromConfig(cfg)
	p.lambdaClient = lambda.NewFromConfig(cfg)
	p.dynamodbClient = dynamodb.NewFromConfig(cfg)
	p.rdsClient = rds.NewFromConfig(cfg)
	p.sqsClient = sqs.NewFromConfig(cfg)
	p.snsClient = sns.NewFromConfig(cfg)
	p.ecrClient = ecr.NewFromConfig(cfg)
	p.ecsClient = ecs.NewFromConfig(cfg)
	p.elbv2Client = elasticloadbalancingv2.NewFromConfig(cfg)
	p.route53Client = route53.NewFromConfig(cfg)
	p.apigatewayClient = apigateway.NewFromConfig(cfg)
	p.autoscalingClient = autoscaling.NewFromConfig(cfg)
	p.acmClient = acm.NewFromConfig(cfg)
	p.cloudfrontClient = cloudfront.NewFromConfig(cfg)
	p.eventbridgeClient = eventbridge.NewFromConfig(cfg)
	p.efsClient = efs.NewFromConfig(cfg)
	p.xrayClient = xray.NewFromConfig(cfg)
	p.globalacceleratorClient = globalaccelerator.NewFromConfig(cfg)
	p.kinesisClient = kinesis.NewFromConfig(cfg)
	p.kafkaClient = kafka.NewFromConfig(cfg)
	p.sfnClient = sfn.NewFromConfig(cfg)
	p.athenaClient = athena.NewFromConfig(cfg)
	p.glueClient = glue.NewFromConfig(cfg)
	p.redshiftClient = redshift.NewFromConfig(cfg)
	p.opensearchClient = opensearch.NewFromConfig(cfg)
	p.appconfigClient = appconfig.NewFromConfig(cfg)

	p.cloudwatchClient = cloudwatch.NewFromConfig(cfg)
	p.cloudwatchlogsClient = cloudwatchlogs.NewFromConfig(cfg)
	p.kmsClient = kms.NewFromConfig(cfg)
	p.secretsmanagerClient = secretsmanager.NewFromConfig(cfg)
	p.codebuildClient = codebuild.NewFromConfig(cfg)
	p.codecommitClient = codecommit.NewFromConfig(cfg)
	p.codedeployClient = codedeploy.NewFromConfig(cfg)
	p.codepipelineClient = codepipeline.NewFromConfig(cfg)

	p.eksClient = eks.NewFromConfig(cfg)
	p.elasticacheClient = elasticache.NewFromConfig(cfg)
	p.apigatewayv2Client = apigatewayv2.NewFromConfig(cfg)
	p.cognitoIdpClient = cognitoidentityprovider.NewFromConfig(cfg)
	p.cognitoIdentityClient = cognitoidentity.NewFromConfig(cfg)
	p.ssmClient = ssm.NewFromConfig(cfg)
	p.wafv2Client = wafv2.NewFromConfig(cfg)
	p.sesv2Client = sesv2.NewFromConfig(cfg)
	p.cloudtrailClient = cloudtrail.NewFromConfig(cfg)

	p.clientsReady = true
	return nil
}

const defaultRegion = "us-east-1"

func (p *Provider) Configure(ctx context.Context, req *pb.ConfigureRequest) (*pb.ConfigureResponse, error) {
	var provConfig struct {
		Region                string `json:"region"`
		Profile               string `json:"profile"`
		Endpoint              string `json:"endpoint"`
		AccessKey             string `json:"accessKey"`
		SecretKey             string `json:"secretKey"`
		SharedCredentialsFile string `json:"sharedCredentialsFile"`
	}
	if len(req.ConfigJson) > 0 {
		if err := json.Unmarshal(req.ConfigJson, &provConfig); err != nil {
			return &pb.ConfigureResponse{Diagnostics: []*pb.Diagnostic{{
				Severity: pb.Diagnostic_ERROR,
				Summary:  "Invalid AWS provider configuration",
				Detail:   err.Error(),
			}}}, nil
		}
	}

	p.region = provConfig.Region
	p.profile = provConfig.Profile
	p.endpoint = provConfig.Endpoint
	p.accessKey = provConfig.AccessKey
	p.secretKey = provConfig.SecretKey
	p.sharedCredentialsFile = provConfig.SharedCredentialsFile
	p.clientsReady = false

	if err := p.ensureClient(ctx); err != nil {
		return &pb.ConfigureResponse{
			Diagnostics: []*pb.Diagnostic{
				{
					Severity: pb.Diagnostic_ERROR,
					Summary:  "Failed to load AWS config",
					Detail:   err.Error(),
				},
			},
		}, nil
	}
	return &pb.ConfigureResponse{}, nil
}

// Region returns the region the provider's clients are configured for.
func (p *Provider) Region() string { return p.region }

// Delete removes a resource. Each apply<Resource> function deletes when it
// receives no desired configuration, so deletion is routed through Apply.
func (p *Provider) Delete(ctx context.Context, req *pb.DeleteRequest) (*pb.DeleteResponse, error) {
	prior := req.CurrentStateJson
	if len(prior) == 0 && req.Id != "" {
		prior, _ = json.Marshal(map[string]string{"id": req.Id})
	}
	if _, err := p.Apply(ctx, &pb.ApplyRequest{
		Type:           req.Type,
		PriorStateJson: prior,
	}); err != nil {
		return nil, err
	}
	return &pb.DeleteResponse{}, nil
}

// Read returns the last known state of a resource. Live reads are not yet
// implemented per resource type, so this reports the resource as present
// with its recorded state (no drift is detected).

func (p *Provider) Plan(ctx context.Context, req *pb.PlanRequest) (*pb.PlanResponse, error) {
	if err := p.ensureClient(ctx); err != nil {
		return nil, err
	}

	switch req.Type {
	case "aws:S3.Bucket":
		return p.planBucket(ctx, req)
	case "aws:EC2.Instance":
		return p.planInstance(ctx, req)
	}

	if req.DesiredConfigJson == nil && req.PriorStateJson != nil {
		return &pb.PlanResponse{Action: pb.PlanResponse_DELETE}, nil
	}
	if req.PriorStateJson == nil {
		return &pb.PlanResponse{Action: pb.PlanResponse_CREATE}, nil
	}
	return planByAttributes(req)
}

func (p *Provider) Apply(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	if err := p.ensureClient(ctx); err != nil {
		return nil, err
	}

	// An existing resource with a desired config is an in-place update.
	if len(req.PriorStateJson) > 0 && len(req.DesiredConfigJson) > 0 {
		if u, ok := inPlaceUpdaters[req.Type]; ok {
			return u.update(p, ctx, req)
		}
	}

	switch req.Type {
	case "aws:S3.Bucket": // Mapping from Pkl type name
		return p.applyBucket(ctx, req)
	case "aws:EC2.Instance":
		return p.applyInstance(ctx, req)
	case "aws:EC2.KeyPair":
		return p.applyKeyPair(ctx, req)
	case "aws:EC2.LaunchTemplate":
		return p.applyLaunchTemplate(ctx, req)
	case "aws:AutoScaling.AutoScalingGroup":
		return p.applyAutoScalingGroup(ctx, req)

	case "aws:EC2.Vpc":
		return p.applyVpc(ctx, req)
	case "aws:EC2.Subnet":
		return p.applySubnet(ctx, req)
	case "aws:EC2.SecurityGroup":
		return p.applySecurityGroup(ctx, req)
	case "aws:EC2.InternetGateway":
		return p.applyInternetGateway(ctx, req)
	case "aws:EC2.ElasticIP":
		return p.applyElasticIP(ctx, req)
	case "aws:EC2.NatGateway":
		return p.applyNatGateway(ctx, req)
	case "aws:EC2.RouteTable":
		return p.applyRouteTable(ctx, req)

	case "aws:IAM.Role":
		return p.applyRole(ctx, req)
	case "aws:IAM.Policy":
		return p.applyPolicy(ctx, req)
	case "aws:Lambda.Function":
		return p.applyFunction(ctx, req)
	case "aws:DynamoDB.Table":
		return p.applyTable(ctx, req)
	case "aws:RDS.Instance":
		return p.applyDBInstance(ctx, req)
	case "aws:SQS.Queue":
		return p.applyQueue(ctx, req)
	case "aws:SNS.Topic":
		return p.applyTopic(ctx, req)
	case "aws:SNS.Subscription":
		return p.applySubscription(ctx, req)
	case "aws:ECR.Repository":
		return p.applyRepository(ctx, req)
	case "aws:ECS.Cluster":
		return p.applyCluster(ctx, req)
	case "aws:ECS.TaskDefinition":
		return p.applyTaskDefinition(ctx, req)
	case "aws:ECS.Service":
		return p.applyService(ctx, req)
	case "aws:ELBv2.LoadBalancer":
		return p.applyLoadBalancer(ctx, req)
	case "aws:ELBv2.TargetGroup":
		return p.applyTargetGroup(ctx, req)
	case "aws:ELBv2.Listener":
		return p.applyListener(ctx, req)
	case "aws:Route53.HostedZone":
		return p.applyHostedZone(ctx, req)
	case "aws:Route53.RecordSet":
		return p.applyRecordSet(ctx, req)
	case "aws:Route53.HealthCheck":
		return p.applyHealthCheck(ctx, req)
	case "aws:APIGateway.RestApi":
		return p.applyRestApi(ctx, req)
	case "aws:APIGateway.ApiResource":
		return p.applyApiResource(ctx, req)
	case "aws:APIGateway.Method":

		return p.applyMethod(ctx, req)
	case "aws:APIGateway.Deployment":
		return p.applyDeployment(ctx, req)
	case "aws:CloudFront.Distribution":
		return p.applyDistribution(ctx, req)
	case "aws:CloudWatch.LogGroup":
		return p.applyLogGroup(ctx, req)
	case "aws:CloudWatch.Alarm":
		return p.applyAlarm(ctx, req)
	case "aws:KMS.Key":
		return p.applyKey(ctx, req)
	case "aws:KMS.Alias":
		return p.applyAlias(ctx, req)
	case "aws:SecretsManager.Secret":
		return p.applySecret(ctx, req)
	case "aws:SecretsManager.SecretPolicy":
		return p.applySecretPolicy(ctx, req)
	case "aws:SecretsManager.SecretVersion":
		return p.applySecretVersion(ctx, req)
	case "aws:ACM.Certificate":
		return p.applyCertificate(ctx, req)
	case "aws:ACM.CertificateValidation":
		return p.applyCertificateValidation(ctx, req)
	case "aws:EventBridge.EventBus":
		return p.applyEventBus(ctx, req)
	case "aws:EventBridge.Rule":
		return p.applyRule(ctx, req)
	case "aws:EventBridge.Target":
		return p.applyTarget(ctx, req)
	case "aws:IAM.InstanceProfile":
		return p.applyInstanceProfile(ctx, req)
	case "aws:S3.BucketPolicy":
		return p.applyBucketPolicy(ctx, req)
	case "aws:S3.BucketObject":
		return p.applyBucketObject(ctx, req)
	case "aws:EC2.Volume":
		return p.applyVolume(ctx, req)
	case "aws:RDS.DBSubnetGroup":
		return p.applyDBSubnetGroup(ctx, req)
	case "aws:RDS.DBParameterGroup":
		return p.applyDBParameterGroup(ctx, req)
	case "aws:RDS.DBCluster":
		return p.applyDBCluster(ctx, req)
	case "aws:EC2.NetworkAcl":
		return p.applyNetworkAcl(ctx, req)
	case "aws:EC2.VpcPeeringConnection":
		return p.applyVpcPeeringConnection(ctx, req)
	case "aws:EC2.TransitGateway":
		return p.applyTransitGateway(ctx, req)
	case "aws:EC2.TransitGatewayAttachment":
		return p.applyTransitGatewayAttachment(ctx, req)
	case "aws:EC2.VpcEndpoint":
		return p.applyVpcEndpoint(ctx, req)
	case "aws:EC2.PlacementGroup":
		return p.applyPlacementGroup(ctx, req)

	case "aws:IAM.User":
		return p.applyUser(ctx, req)
	case "aws:IAM.Group":
		return p.applyGroup(ctx, req)
	case "aws:IAM.PolicyAttachment":
		return p.applyPolicyAttachment(ctx, req)
	case "aws:IAM.ServiceLinkedRole":
		return p.applyServiceLinkedRole(ctx, req)

	case "aws:Lambda.Layer":
		return p.applyLayer(ctx, req)
	case "aws:Lambda.Permission":
		return p.applyPermission(ctx, req)

	case "aws:EFS.FileSystem":
		return p.applyFileSystem(ctx, req)
	case "aws:EFS.MountTarget":
		return p.applyMountTarget(ctx, req)
	case "aws:S3.BucketLifecycle":
		return p.applyBucketLifecycle(ctx, req)
	case "aws:S3.BucketNotification":
		return p.applyBucketNotification(ctx, req)
	case "aws:ELBv2.ListenerRule":
		return p.applyListenerRule(ctx, req)
	case "aws:CloudWatch.LogStream":
		return p.applyLogStream(ctx, req)
	case "aws:CloudWatch.Dashboard":
		return p.applyDashboard(ctx, req)
	case "aws:CodeBuild.Project":
		return p.applyProject(ctx, req)
	case "aws:CodePipeline.Pipeline":
		return p.applyPipeline(ctx, req)
	case "aws:CodeDeploy.Application":
		return p.applyApplication(ctx, req)
	case "aws:CodeDeploy.DeploymentGroup":
		return p.applyDeploymentGroup(ctx, req)
	case "aws:CodeCommit.Repository":
		return p.applyCodeCommitRepository(ctx, req)
	case "aws:XRay.Group":
		return p.applyXRayGroup(ctx, req)
	case "aws:XRay.SamplingRule":
		return p.applySamplingRule(ctx, req)
	case "aws:GlobalAccelerator.Accelerator":
		return p.applyAccelerator(ctx, req)
	case "aws:GlobalAccelerator.Listener":
		return p.applyGlobalAcceleratorListener(ctx, req)
	case "aws:GlobalAccelerator.EndpointGroup":
		return p.applyEndpointGroup(ctx, req)
	case "aws:Kinesis.Stream":
		return p.applyStream(ctx, req)
	case "aws:MSK.Cluster":
		return p.applyMSKCluster(ctx, req)
	case "aws:APIGateway.Integration":
		return p.applyIntegration(ctx, req)
	case "aws:StepFunctions.StateMachine":
		return p.applyStateMachine(ctx, req)
	case "aws:AppConfig.Application":
		return p.applyAppConfigApplication(ctx, req)
	case "aws:AppConfig.Environment":
		return p.applyAppConfigEnvironment(ctx, req)
	case "aws:AppConfig.ConfigurationProfile":
		return p.applyAppConfigProfile(ctx, req)
	case "aws:Athena.Workgroup":
		return p.applyWorkgroup(ctx, req)
	case "aws:Athena.NamedQuery":
		return p.applyNamedQuery(ctx, req)
	case "aws:Glue.CatalogDatabase":
		return p.applyCatalogDatabase(ctx, req)
	case "aws:Glue.Crawler":
		return p.applyCrawler(ctx, req)
	case "aws:Glue.Job":
		return p.applyJob(ctx, req)
	case "aws:Glue.Trigger":
		return p.applyTrigger(ctx, req)
	case "aws:Redshift.Cluster":
		return p.applyRedshiftCluster(ctx, req)
	case "aws:Redshift.SubnetGroup":
		return p.applyRedshiftSubnetGroup(ctx, req)
	case "aws:OpenSearch.Domain":
		return p.applyOpenSearchDomain(ctx, req)

	// EKS
	case "aws:EKS.Cluster":
		return p.applyEKSCluster(ctx, req)
	case "aws:EKS.NodeGroup":
		return p.applyEKSNodeGroup(ctx, req)
	case "aws:EKS.FargateProfile":
		return p.applyEKSFargateProfile(ctx, req)
	case "aws:EKS.Addon":
		return p.applyEKSAddon(ctx, req)

	// ElastiCache
	case "aws:ElastiCache.ReplicationGroup":
		return p.applyReplicationGroup(ctx, req)
	case "aws:ElastiCache.CacheCluster":
		return p.applyCacheCluster(ctx, req)
	case "aws:ElastiCache.SubnetGroup":
		return p.applyCacheSubnetGroup(ctx, req)
	case "aws:ElastiCache.ParameterGroup":
		return p.applyCacheParameterGroup(ctx, req)

	// API Gateway V2
	case "aws:APIGatewayV2.Api":
		return p.applyApiV2(ctx, req)
	case "aws:APIGatewayV2.Stage":
		return p.applyStageV2(ctx, req)
	case "aws:APIGatewayV2.Route":
		return p.applyRouteV2(ctx, req)
	case "aws:APIGatewayV2.Integration":
		return p.applyIntegrationV2(ctx, req)
	case "aws:APIGatewayV2.DomainName":
		return p.applyDomainNameV2(ctx, req)

	// Cognito
	case "aws:Cognito.UserPool":
		return p.applyUserPool(ctx, req)
	case "aws:Cognito.UserPoolClient":
		return p.applyUserPoolClient(ctx, req)
	case "aws:Cognito.IdentityPool":
		return p.applyIdentityPool(ctx, req)

	// SSM
	case "aws:SSM.Parameter":
		return p.applySSMParameter(ctx, req)

	// WAFv2
	case "aws:WAFv2.WebACL":
		return p.applyWebACL(ctx, req)
	case "aws:WAFv2.IPSet":
		return p.applyIPSet(ctx, req)
	case "aws:WAFv2.RuleGroup":
		return p.applyWAFRuleGroup(ctx, req)

	// SES
	case "aws:SES.EmailIdentity":
		return p.applyEmailIdentity(ctx, req)
	case "aws:SES.ConfigurationSet":
		return p.applyConfigurationSet(ctx, req)

	// CloudTrail
	case "aws:CloudTrail.Trail":
		return p.applyTrail(ctx, req)

	// VPN (uses EC2 client)
	case "aws:VPN.VpnGateway":
		return p.applyVpnGateway(ctx, req)
	case "aws:VPN.CustomerGateway":
		return p.applyCustomerGateway(ctx, req)
	case "aws:VPN.VpnConnection":
		return p.applyVpnConnection(ctx, req)
	}

	return nil, fmt.Errorf("unknown resource type: %s", req.Type)
}
