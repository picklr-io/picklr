package aws

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"sort"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	dynamodbtypes "github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	iamtypes "github.com/aws/aws-sdk-go-v2/service/iam/types"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	lambdatypes "github.com/aws/aws-sdk-go-v2/service/lambda/types"
	"github.com/aws/aws-sdk-go-v2/service/rds"
	rdstypes "github.com/aws/aws-sdk-go-v2/service/rds/types"
	"github.com/aws/aws-sdk-go-v2/service/sns"
	snstypes "github.com/aws/aws-sdk-go-v2/service/sns/types"
	"github.com/aws/aws-sdk-go-v2/service/sqs"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
	"github.com/picklr-io/picklr/providers/internal/changes"
)

// inPlaceUpdater changes a resource without replacing it. It only runs when
// every changed attribute is in attrs; any other change replaces the resource.
type inPlaceUpdater struct {
	attrs  map[string]bool
	update func(p *Provider, ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error)
	// forces, when set, names attributes in attrs whose particular change
	// can't be made in place (e.g. shrinking a volume), so it replaces.
	forces func(prior, desired []byte) []string
}

func attrSet(names ...string) map[string]bool {
	m := make(map[string]bool, len(names))
	for _, n := range names {
		m[n] = true
	}
	return m
}

var inPlaceUpdaters = map[string]inPlaceUpdater{
	"aws:SNS.Topic": {
		attrs:  attrSet("display_name", "kms_master_key_id", "tags"),
		update: (*Provider).updateTopic,
	},
	"aws:SQS.Queue": {
		attrs: attrSet("visibility_timeout", "message_retention_period", "delay_seconds",
			"receive_message_wait_time_seconds", "redrive_policy", "content_based_deduplication", "tags"),
		update: (*Provider).updateQueue,
	},
	"aws:IAM.Role": {
		attrs:  attrSet("assume_role_policy", "tags"),
		update: (*Provider).updateRole,
	},
	"aws:Lambda.Function": {
		attrs: attrSet("runtime", "handler", "role", "code", "code_sha256",
			"description", "memory_size", "timeout", "environment", "layers", "tags"),
		update: (*Provider).updateFunction,
	},
	"aws:DynamoDB.Table": {
		attrs: attrSet("billing_mode", "read_capacity", "write_capacity", "ttl_attribute",
			"point_in_time_recovery", "deletion_protection", "tags"),
		update: (*Provider).updateTable,
	},
	"aws:CloudWatch.LogGroup": {
		attrs:  attrSet("retention_in_days"),
		update: (*Provider).updateLogGroup,
	},
	"aws:S3.Bucket": {
		attrs:  attrSet("acl", "versioning", "tags", "force_destroy"),
		update: (*Provider).updateBucket,
	},
	"aws:S3.BucketObject": {
		attrs: attrSet("source", "source_sha256", "content", "content_type"),
		update: func(p *Provider, ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
			var desired BucketObjectConfig
			if err := decodeDesired(req.DesiredConfigJson, &desired); err != nil {
				return nil, fmt.Errorf("failed to unmarshal desired: %w", err)
			}
			return p.putBucketObject(ctx, desired)
		},
	},
	"aws:RDS.Instance": {
		attrs: attrSet("instance_class", "allocated_storage", "master_user_password",
			"backup_retention_period", "multi_az", "deletion_protection", "publicly_accessible", "tags"),
		update: (*Provider).updateDBInstance,
	},
	// Tags are added by the parameter's tagger (registerTaggers).
	"aws:SSM.Parameter": {
		attrs:  attrSet("value", "description", "tier", "parameter_type", "key_id", "data_type"),
		update: (*Provider).updateSSMParameter,
	},
	"aws:SecretsManager.Secret": {
		attrs:  attrSet("description", "kms_key_id"),
		update: (*Provider).updateSecret,
	},
	// PutSecretValue stores a new version, as creating one does.
	"aws:SecretsManager.SecretVersion": {
		attrs:  attrSet("secret_string"),
		update: (*Provider).applySecretVersion,
	},
	// Tags are added by the EC2 tag updater (ec2Tagged).
	// A new default version keeps the policy's attachments.
	"aws:IAM.Policy": {
		attrs:  attrSet("policy"),
		update: (*Provider).updatePolicy,
	},
	"aws:KMS.Key": {
		attrs:  attrSet("description", "policy", "enabled", "enable_key_rotation"),
		update: (*Provider).updateKey,
	},
	// Tags are added by the repository's tagger (ecr_update.go).
	"aws:ECR.Repository": {
		attrs:  attrSet("image_tag_mutability", "scan_on_push", "lifecycle_policy"),
		update: (*Provider).updateRepository,
	},
	"aws:EventBridge.Rule": {
		attrs:  attrSet("EventPattern", "ScheduleExpression", "Description", "State"),
		update: (*Provider).applyRule,
	},
	// Tags are added by the state machine's tagger (registerTaggers).
	"aws:StepFunctions.StateMachine": {
		attrs:  attrSet("definition", "role_arn"),
		update: (*Provider).updateStateMachine,
	},
	// Tags are added by the stream's tagger (registerTaggers).
	"aws:Kinesis.Stream": {
		attrs:  attrSet("shard_count", "retention_period_hours", "stream_mode_details"),
		update: (*Provider).updateStream,
	},
	"aws:EC2.Volume": {
		attrs:  attrSet("size", "volume_type"),
		update: (*Provider).updateVolume,
		forces: volumeShrinks,
	},
	"aws:EC2.Subnet": {
		attrs:  attrSet("map_public_ip_on_launch"),
		update: (*Provider).updateSubnet,
	},
	// Tags are added by the pools' taggers (registerTaggers).
	"aws:Cognito.UserPool": {
		attrs: attrSet("password_policy", "allow_user_self_sign_up", "auto_verified_attributes",
			"mfa_configuration", "email_configuration"),
		update: (*Provider).updateUserPool,
	},
	"aws:Cognito.UserPoolClient": {
		attrs: attrSet("client_name", "allowed_oauth_flows", "allowed_oauth_scopes",
			"allowed_oauth_flows_user_pool_client", "callback_urls", "logout_urls",
			"supported_identity_providers", "access_token_validity", "id_token_validity",
			"refresh_token_validity", "explicit_auth_flows"),
		update: (*Provider).updateUserPoolClient,
	},
	"aws:Cognito.IdentityPool": {
		attrs:  attrSet("identity_pool_name", "allow_unauthenticated_identities", "cognito_identity_providers"),
		update: (*Provider).updateIdentityPool,
	},
	// Tags are added by the domain's tagger (registerTaggers).
	"aws:OpenSearch.Domain": {
		attrs:  attrSet("cluster_config", "ebs_options"),
		update: (*Provider).updateOpenSearchDomain,
	},
	"aws:SNS.Subscription": {
		attrs:  attrSet("filter_policy", "filter_policy_scope", "raw_message_delivery", "redrive_policy"),
		update: (*Provider).updateSubscription,
	},
	// Tags are added by the API's tagger (registerTaggers).
	"aws:APIGatewayV2.Api": {
		attrs:  attrSet("api_name", "description", "cors_configuration", "disable_execute_api_endpoint"),
		update: (*Provider).updateApiV2,
	},
	// Tags are added by the cluster's tagger (registerTaggers).
	"aws:Redshift.Cluster": {
		attrs:  attrSet("node_type", "cluster_type", "number_of_nodes", "master_user_password"),
		update: (*Provider).updateRedshiftCluster,
	},
	// Tags are added by the file system's tagger (registerTaggers).
	"aws:EFS.FileSystem": {
		attrs:  attrSet("transition_to_ia", "transition_to_archive", "transition_to_primary_storage_class"),
		update: (*Provider).updateFileSystem,
	},
	// Tags are added by the web ACL's tagger (registerTaggers).
	"aws:WAFv2.WebACL": {
		attrs: attrSet("description", "default_action", "rules", "cloud_watch_metrics_enabled",
			"metric_name", "sampled_requests_enabled"),
		update: (*Provider).updateWebACL,
	},
	// Tags are added by the IP set's tagger (registerTaggers).
	"aws:WAFv2.IPSet": {
		attrs:  attrSet("addresses", "description"),
		update: (*Provider).updateIPSet,
	},
	// Tags are added by the trail's tagger (registerTaggers).
	"aws:CloudTrail.Trail": {
		attrs:  attrSet(append(trailSettings, "enable_logging")...),
		update: (*Provider).updateTrail,
	},
	// Tags are added by the cluster's tagger (registerTaggers).
	"aws:RDS.DBCluster": {
		attrs: attrSet("backup_retention_period", "preferred_backup_window", "preferred_maintenance_window",
			"deletion_protection", "master_user_password"),
		update: (*Provider).updateDBCluster,
	},
	"aws:Route53.HealthCheck": {
		attrs: attrSet("ip_address", "port", "resource_path", "fully_qualified_domain_name",
			"failure_threshold"),
		update: (*Provider).updateHealthCheck,
		forces: healthCheckRemovals,
	},
	"aws:KMS.Alias": {
		attrs:  attrSet("target_key_id"),
		update: (*Provider).updateAlias,
	},
	// PutResourcePolicy replaces the policy, as on create.
	"aws:SecretsManager.SecretPolicy": {
		attrs:  attrSet("resource_policy", "block_public_policy"),
		update: (*Provider).applySecretPolicy,
	},
	// The S3 Put calls replace the whole configuration, as on create.
	"aws:S3.BucketPolicy": {
		attrs:  attrSet("policy"),
		update: (*Provider).applyBucketPolicy,
	},
	"aws:S3.BucketLifecycle": {
		attrs:  attrSet("rules"),
		update: (*Provider).applyBucketLifecycle,
	},
	"aws:S3.BucketNotification": {
		attrs:  attrSet("lambda_function_configurations"),
		update: (*Provider).applyBucketNotification,
	},
	"aws:ELBv2.LoadBalancer": {
		attrs:  attrSet("subnets", "security_groups", "idle_timeout_seconds", "deletion_protection"),
		update: (*Provider).updateLoadBalancer,
	},
	"aws:ELBv2.ListenerRule": {
		attrs:  attrSet("priority", "actions", "conditions"),
		update: (*Provider).updateListenerRule,
	},
	// PutTargets replaces a target with the same ID, as on create.
	"aws:EventBridge.Target": {
		attrs:  attrSet("Targets"),
		update: (*Provider).applyTarget,
		forces: eventTargetIDChanges,
	},
	"aws:EC2.LaunchTemplate": {
		attrs: attrSet("image_id", "instance_type", "key_name", "user_data", "iam_instance_profile",
			"security_group_ids", "block_device_mappings"),
		update: (*Provider).updateLaunchTemplate,
	},
	"aws:EC2.VpcEndpoint": {
		attrs:  attrSet("route_table_ids", "subnet_ids", "security_group_ids", "policy"),
		update: (*Provider).updateVpcEndpoint,
	},
	// Tags are added by the group's tagger (registerTaggers).
	"aws:RDS.DBParameterGroup": {
		attrs:  attrSet("parameters"),
		update: (*Provider).updateDBParameterGroup,
	},
	// Tags are added by the group's tagger (registerTaggers).
	"aws:RDS.DBSubnetGroup": {
		attrs:  attrSet("description", "subnet_ids"),
		update: (*Provider).updateDBSubnetGroup,
	},
	// Tags are added by the EC2 tag updater (ec2Tagged).
	"aws:EC2.Vpc": {
		attrs:  attrSet("enable_dns_support", "enable_dns_hostnames"),
		update: (*Provider).updateVpc,
	},
	// Tags are added by the EC2 tag updater (ec2Tagged).
	"aws:EC2.NetworkAcl": {
		attrs:  attrSet("ingress", "egress"),
		update: (*Provider).updateNetworkAcl,
	},
	"aws:APIGateway.RestApi": {
		attrs:  attrSet("description"),
		update: (*Provider).updateRestApi,
	},
	"aws:Route53.HostedZone": {
		attrs:  attrSet("comment"),
		update: (*Provider).updateHostedZone,
	},
	"aws:Glue.CatalogDatabase": {
		attrs:  attrSet("description", "location_uri"),
		update: (*Provider).updateCatalogDatabase,
	},
	// Tags are added by the rule group's tagger (registerTaggers).
	"aws:WAFv2.RuleGroup": {
		attrs: attrSet("description", "cloud_watch_metrics_enabled", "metric_name",
			"sampled_requests_enabled"),
		update: (*Provider).updateRuleGroup,
	},
	// Tags are added by the EC2 tag updater (ec2Tagged).
	"aws:EC2.RouteTable": {
		attrs:  attrSet("routes"),
		update: (*Provider).updateRouteTable,
	},
	// Tags are added by the EC2 tag updater (ec2Tagged).
	"aws:EC2.TransitGateway": {
		attrs: attrSet("description", "dns_support", "vpn_ecmp_support", "auto_accept_shared_attachments",
			"default_route_table_association", "default_route_table_propagation"),
		update: (*Provider).updateTransitGateway,
	},
	"aws:APIGatewayV2.Route": {
		attrs: attrSet("route_key", "target", "integration_id", "authorization_type", "authorizer_id",
			"operation_name"),
		update: (*Provider).updateRouteV2,
	},
	"aws:APIGatewayV2.Integration": {
		attrs: attrSet("integration_uri", "integration_method", "passthrough_behavior", "connection_type",
			"connection_id", "payload_format_version", "timeout_in_millis"),
		update: (*Provider).updateIntegrationV2,
	},
	// Tags are added by the node group's tagger (registerTaggers).
	"aws:EKS.NodeGroup": {
		attrs:  attrSet("scaling_config", "labels"),
		update: (*Provider).updateEKSNodeGroup,
	},
	// Tags are added by the cluster's tagger (registerTaggers).
	"aws:EKS.Cluster": {
		attrs:  attrSet("vpc_config", "enabled_log_types"),
		update: (*Provider).updateEKSCluster,
		forces: eksClusterNetworkChanges,
	},
	// Pipelines have no tags.
	"aws:CodePipeline.Pipeline": {
		attrs:  attrSet("role_arn", "artifact_store", "stages"),
		update: (*Provider).updatePipeline,
	},
	// Tags are added by the EC2 tag updater (ec2Tagged).
	"aws:EC2.VpcPeeringConnection": {
		attrs:  attrSet("requester_allow_remote_vpc_dns_resolution", "accepter_allow_remote_vpc_dns_resolution"),
		update: (*Provider).updateVpcPeeringConnection,
	},
	// Tags are added by the user's tagger (registerTaggers).
	"aws:IAM.User": {
		attrs:  attrSet("path"),
		update: (*Provider).updateUser,
	},
	// ECS clusters have no tags in Picklr yet.
	"aws:ECS.Cluster": {
		attrs:  attrSet("container_insights", "capacity_providers", "default_capacity_provider_strategy"),
		update: (*Provider).updateECSCluster,
	},
	// Tags are added by the EC2 tag updater (ec2Tagged).
	"aws:EC2.TransitGatewayAttachment": {
		attrs:  attrSet("subnet_ids", "dns_support", "ipv6_support", "appliance_mode_support"),
		update: (*Provider).updateTransitGatewayAttachment,
	},
	// Tags are added by the AppConfig taggers (registerTaggers).
	"aws:AppConfig.Application": {
		attrs:  attrSet("description"),
		update: (*Provider).updateAppConfigApplication,
	},
	"aws:AppConfig.ConfigurationProfile": {
		attrs:  attrSet("description", "retrieval_role_arn"),
		update: (*Provider).updateAppConfigProfile,
		forces: profileRoleRemoved,
	},
	// Instance profiles have no tags in Picklr.
	"aws:IAM.InstanceProfile": {
		attrs:  attrSet("role"),
		update: (*Provider).updateInstanceProfile,
	},
	// Mount targets have no tags.
	"aws:EFS.MountTarget": {
		attrs:  attrSet("security_groups"),
		update: (*Provider).updateMountTarget,
		forces: mountTargetGroupsRemoved,
	},
	// Tags are added by the EC2 tag updater (ec2Tagged).
	"aws:EC2.InternetGateway": {
		attrs:  attrSet("vpc_id"),
		update: (*Provider).updateInternetGateway,
	},
	// Tags are added by the EC2 tag updater (ec2Tagged).
	"aws:VPN.VpnGateway": {
		attrs:  attrSet("vpc_id"),
		update: (*Provider).updateVpnGateway,
	},
	// Service-linked roles have no tags in Picklr.
	"aws:IAM.ServiceLinkedRole": {
		attrs:  attrSet("description"),
		update: (*Provider).updateServiceLinkedRole,
	},
	// Tags are added by the replication group's tagger (registerTaggers).
	"aws:ElastiCache.ReplicationGroup": {
		attrs: attrSet("replication_group_description", "node_type", "engine_version", "automatic_failover_enabled",
			"multi_az_enabled", "snapshot_retention_limit", "snapshot_window", "parameter_group_name", "security_group_ids"),
		update: (*Provider).updateReplicationGroup,
	},
	// Policy attachments have no tags.
	"aws:IAM.PolicyAttachment": {
		attrs:  attrSet("users", "roles", "groups"),
		update: (*Provider).updatePolicyAttachment,
	},
	// Tags are added by the EC2 tag updater (ec2Tagged).
	"aws:EC2.ElasticIP": {
		attrs:  attrSet("instance_id", "network_interface_id"),
		update: (*Provider).updateElasticIP,
	},
	"aws:CloudFront.Distribution": {
		attrs:  attrSet("enabled", "price_class", "origins", "default_cache_behavior", "ordered_cache_behaviors"),
		update: (*Provider).updateDistribution,
	},
	"aws:EC2.Instance": {
		attrs:  attrSet("instance_type"),
		update: (*Provider).updateInstanceType,
	},
	"aws:EC2.SecurityGroup": {
		attrs:  attrSet("ingress", "egress"),
		update: (*Provider).updateSecurityGroup,
	},
	"aws:Route53.RecordSet": {
		attrs:  attrSet("ttl", "records", "alias"),
		update: (*Provider).applyRecordSet,
	},
	"aws:ELBv2.Listener": {
		attrs:  attrSet("port", "protocol", "default_actions"),
		update: (*Provider).updateListener,
	},
	"aws:ELBv2.TargetGroup": {
		attrs:  attrSet(targetGroupHealthAttrs...),
		update: (*Provider).updateTargetGroup,
	},
}

// ec2Tagged lists the EC2 resources whose tags change in place (and are read
// back for drift), with the state attribute holding their EC2 resource ID.
var ec2Tagged = map[string]string{
	"aws:EC2.Instance":                 "id",
	"aws:EC2.Vpc":                      "id",
	"aws:EC2.Subnet":                   "id",
	"aws:EC2.InternetGateway":          "id",
	"aws:EC2.RouteTable":               "id",
	"aws:EC2.NatGateway":               "id",
	"aws:EC2.NetworkAcl":               "id",
	"aws:EC2.ElasticIP":                "allocationId",
	"aws:EC2.Volume":                   "id",
	"aws:EC2.VpcEndpoint":              "id",
	"aws:EC2.VpcPeeringConnection":     "id",
	"aws:EC2.TransitGateway":           "id",
	"aws:EC2.TransitGatewayAttachment": "id",
	"aws:EC2.PlacementGroup":           "id",
	// VPN gateways and connections are EC2 resources too.
	"aws:VPN.VpnGateway":      "vpnGatewayId",
	"aws:VPN.CustomerGateway": "customerGatewayId",
	"aws:VPN.VpnConnection":   "vpnConnectionId",
}

func init() {
	for typ, idKey := range ec2Tagged {
		if base, ok := inPlaceUpdaters[typ]; ok {
			inPlaceUpdaters[typ] = withTags(base, ec2TagUpdater(idKey))
		} else {
			inPlaceUpdaters[typ] = ec2TagUpdater(idKey)
		}
	}
}

// planByAttributes is the plan for resources without dedicated plan logic: an
// update when every changed attribute can change in place, otherwise a
// replacement that names the attributes forcing it.
func planByAttributes(req *pb.PlanRequest) (*pb.PlanResponse, error) {
	if len(req.PriorInputsJson) == 0 {
		// No record of what was applied: the safe choice is to recreate.
		return &pb.PlanResponse{Action: pb.PlanResponse_REPLACE}, nil
	}
	changed, err := changes.Keys(req.PriorInputsJson, req.DesiredConfigJson)
	if err != nil {
		return nil, err
	}
	if len(changed) == 0 {
		return &pb.PlanResponse{Action: pb.PlanResponse_NOOP}, nil
	}
	forced := changed
	if u, ok := inPlaceUpdaters[req.Type]; ok {
		forced = changes.Outside(changed, u.attrs)
		if u.forces != nil {
			forced = append(forced, u.forces(req.PriorInputsJson, req.DesiredConfigJson)...)
			sort.Strings(forced)
		}
	}
	if len(forced) == 0 {
		return &pb.PlanResponse{Action: pb.PlanResponse_UPDATE, ChangedAttributes: changed}, nil
	}
	return &pb.PlanResponse{
		Action:            pb.PlanResponse_REPLACE,
		ChangedAttributes: changed,
		RequiresReplace:   forced,
	}, nil
}

// decodeUpdate unmarshals the prior inputs, the desired config and the prior
// state of an update request.
func decodeUpdate(req *pb.ApplyRequest, prior, desired, state any) error {
	if len(req.PriorInputsJson) > 0 {
		if err := json.Unmarshal(req.PriorInputsJson, prior); err != nil {
			return fmt.Errorf("failed to unmarshal prior inputs: %w", err)
		}
	}
	if err := decodeDesired(req.DesiredConfigJson, desired); err != nil {
		return fmt.Errorf("failed to unmarshal desired: %w", err)
	}
	if err := json.Unmarshal(req.PriorStateJson, state); err != nil {
		return fmt.Errorf("failed to unmarshal prior state: %w", err)
	}
	return nil
}

// tagChanges returns the tags to set and the keys to remove.
func tagChanges(prior, desired map[string]string) (map[string]string, []string) {
	set := map[string]string{}
	for k, v := range desired {
		if old, ok := prior[k]; !ok || old != v {
			set[k] = v
		}
	}
	var remove []string
	for k := range prior {
		if _, ok := desired[k]; !ok {
			remove = append(remove, k)
		}
	}
	sort.Strings(remove)
	return set, remove
}

// unchanged returns the prior state as the new state; in-place updates keep
// identifiers.
func unchanged(req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	return &pb.ApplyResponse{NewStateJson: req.PriorStateJson}, nil
}

// marshalNewState returns state as the new state, for in-place updates that
// change a recorded attribute such as a name.
func marshalNewState(state any) (*pb.ApplyResponse, error) {
	stateJSON, err := json.Marshal(state)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal state: %w", err)
	}
	return &pb.ApplyResponse{NewStateJson: stateJSON}, nil
}

func (p *Provider) updateTopic(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired TopicConfig
	var state TopicState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	setAttr := func(name, value string) error {
		_, err := p.snsClient.SetTopicAttributes(ctx, &sns.SetTopicAttributesInput{
			TopicArn: &state.ARN, AttributeName: aws.String(name), AttributeValue: aws.String(value),
		})
		if err != nil {
			return fmt.Errorf("failed to set topic %s: %w", name, err)
		}
		return nil
	}
	if prior.DisplayName != desired.DisplayName {
		if err := setAttr("DisplayName", desired.DisplayName); err != nil {
			return nil, err
		}
	}
	if prior.KmsMasterKeyId != desired.KmsMasterKeyId {
		if err := setAttr("KmsMasterKeyId", desired.KmsMasterKeyId); err != nil {
			return nil, err
		}
	}
	set, remove := tagChanges(prior.Tags, desired.Tags)
	if len(set) > 0 {
		var tags []snstypes.Tag
		for k, v := range set {
			tags = append(tags, snstypes.Tag{Key: aws.String(k), Value: aws.String(v)})
		}
		if _, err := p.snsClient.TagResource(ctx, &sns.TagResourceInput{ResourceArn: &state.ARN, Tags: tags}); err != nil {
			return nil, fmt.Errorf("failed to tag topic: %w", err)
		}
	}
	if len(remove) > 0 {
		if _, err := p.snsClient.UntagResource(ctx, &sns.UntagResourceInput{ResourceArn: &state.ARN, TagKeys: remove}); err != nil {
			return nil, fmt.Errorf("failed to untag topic: %w", err)
		}
	}
	return unchanged(req)
}

func (p *Provider) updateQueue(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired QueueConfig
	var state QueueState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	attrs := map[string]string{
		"VisibilityTimeout":             fmt.Sprintf("%d", desired.VisibilityTimeout),
		"MessageRetentionPeriod":        fmt.Sprintf("%d", desired.MessageRetentionPeriod),
		"DelaySeconds":                  fmt.Sprintf("%d", desired.DelaySeconds),
		"ReceiveMessageWaitTimeSeconds": fmt.Sprintf("%d", desired.ReceiveMessageWaitTimeSeconds),
		"RedrivePolicy":                 desired.RedrivePolicy,
	}
	if desired.FifoQueue {
		attrs["ContentBasedDeduplication"] = fmt.Sprintf("%t", desired.ContentBasedDeduplication)
	}
	if _, err := p.sqsClient.SetQueueAttributes(ctx, &sqs.SetQueueAttributesInput{QueueUrl: &state.URL, Attributes: attrs}); err != nil {
		return nil, fmt.Errorf("failed to update queue attributes: %w", err)
	}
	set, remove := tagChanges(prior.Tags, desired.Tags)
	if len(set) > 0 {
		if _, err := p.sqsClient.TagQueue(ctx, &sqs.TagQueueInput{QueueUrl: &state.URL, Tags: set}); err != nil {
			return nil, fmt.Errorf("failed to tag queue: %w", err)
		}
	}
	if len(remove) > 0 {
		if _, err := p.sqsClient.UntagQueue(ctx, &sqs.UntagQueueInput{QueueUrl: &state.URL, TagKeys: remove}); err != nil {
			return nil, fmt.Errorf("failed to untag queue: %w", err)
		}
	}
	return unchanged(req)
}

func (p *Provider) updateRole(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired RoleConfig
	var state RoleState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	if prior.AssumeRolePolicy != desired.AssumeRolePolicy {
		if _, err := p.iamClient.UpdateAssumeRolePolicy(ctx, &iam.UpdateAssumeRolePolicyInput{
			RoleName: &state.Name, PolicyDocument: &desired.AssumeRolePolicy,
		}); err != nil {
			return nil, fmt.Errorf("failed to update assume role policy: %w", err)
		}
	}
	set, remove := tagChanges(prior.Tags, desired.Tags)
	if len(set) > 0 {
		var tags []iamtypes.Tag
		for k, v := range set {
			tags = append(tags, iamtypes.Tag{Key: aws.String(k), Value: aws.String(v)})
		}
		if _, err := p.iamClient.TagRole(ctx, &iam.TagRoleInput{RoleName: &state.Name, Tags: tags}); err != nil {
			return nil, fmt.Errorf("failed to tag role: %w", err)
		}
	}
	if len(remove) > 0 {
		if _, err := p.iamClient.UntagRole(ctx, &iam.UntagRoleInput{RoleName: &state.Name, TagKeys: remove}); err != nil {
			return nil, fmt.Errorf("failed to untag role: %w", err)
		}
	}
	return unchanged(req)
}

func (p *Provider) updateFunction(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired FunctionConfig
	var state FunctionState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	if functionConfigChanged(prior, desired) {
		in := &lambda.UpdateFunctionConfigurationInput{
			FunctionName: &state.Name,
			Runtime:      lambdatypes.Runtime(desired.Runtime),
			Handler:      &desired.Handler,
			Role:         &desired.Role,
			Description:  aws.String(aws.ToString(desired.Description)),
			MemorySize:   desired.MemorySize,
			Timeout:      desired.Timeout,
			Environment:  functionEnvironment(desired.Environment),
			// An empty list removes every layer.
			Layers: append([]string{}, desired.Layers...),
		}
		// Settings removed from the configuration go back to AWS's defaults.
		if in.MemorySize == nil && prior.MemorySize != nil {
			in.MemorySize = aws.Int32(128)
		}
		if in.Timeout == nil && prior.Timeout != nil {
			in.Timeout = aws.Int32(3)
		}
		if in.Environment == nil && prior.Environment != nil {
			in.Environment = &lambdatypes.Environment{Variables: map[string]string{}}
		}
		if _, err := p.lambdaClient.UpdateFunctionConfiguration(ctx, in); err != nil {
			return nil, fmt.Errorf("failed to update function configuration: %w", err)
		}
		// Configuration and code updates can't overlap.
		if err := lambda.NewFunctionUpdatedV2Waiter(p.lambdaClient).Wait(ctx,
			&lambda.GetFunctionInput{FunctionName: &state.Name}, 5*time.Minute); err != nil {
			return nil, fmt.Errorf("waiting for function configuration update: %w", err)
		}
	}
	if prior.Code != desired.Code || prior.CodeSHA256 != desired.CodeSHA256 {
		zip, err := readCode(desired.Code)
		if err != nil {
			return nil, fmt.Errorf("failed to read code file: %w", err)
		}
		if _, err := p.lambdaClient.UpdateFunctionCode(ctx, &lambda.UpdateFunctionCodeInput{
			FunctionName: &state.Name,
			ZipFile:      zip,
		}); err != nil {
			return nil, fmt.Errorf("failed to update function code: %w", err)
		}
	}
	if set, remove := tagChanges(prior.Tags, desired.Tags); len(set) > 0 || len(remove) > 0 {
		if len(set) > 0 {
			if _, err := p.lambdaClient.TagResource(ctx, &lambda.TagResourceInput{Resource: &state.ARN, Tags: set}); err != nil {
				return nil, fmt.Errorf("failed to tag function: %w", err)
			}
		}
		if len(remove) > 0 {
			if _, err := p.lambdaClient.UntagResource(ctx, &lambda.UntagResourceInput{Resource: &state.ARN, TagKeys: remove}); err != nil {
				return nil, fmt.Errorf("failed to untag function: %w", err)
			}
		}
	}
	return unchanged(req)
}

// functionConfigChanged reports whether an UpdateFunctionConfiguration call
// is needed to go from prior to desired.
func functionConfigChanged(prior, desired FunctionConfig) bool {
	return prior.Runtime != desired.Runtime || prior.Handler != desired.Handler || prior.Role != desired.Role ||
		aws.ToString(prior.Description) != aws.ToString(desired.Description) ||
		!equalInt32(prior.MemorySize, desired.MemorySize) || !equalInt32(prior.Timeout, desired.Timeout) ||
		!maps.Equal(prior.Environment, desired.Environment) || (prior.Environment == nil) != (desired.Environment == nil) ||
		!slices.Equal(prior.Layers, desired.Layers)
}

func equalInt32(a, b *int32) bool {
	return (a == nil) == (b == nil) && (a == nil || *a == *b)
}

func (p *Provider) updateTable(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired TableConfig
	var state TableState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	// DynamoDB takes one kind of change per UpdateTable call.
	if prior.BillingMode != desired.BillingMode || !equalInt64(prior.ReadCapacity, desired.ReadCapacity) ||
		!equalInt64(prior.WriteCapacity, desired.WriteCapacity) {
		if _, err := p.dynamodbClient.UpdateTable(ctx, &dynamodb.UpdateTableInput{
			TableName:             &state.Name,
			BillingMode:           dynamodbtypes.BillingMode(desired.BillingMode),
			ProvisionedThroughput: tableThroughput(desired),
		}); err != nil {
			return nil, fmt.Errorf("failed to update table capacity: %w", err)
		}
	}
	if aws.ToBool(prior.DeletionProtection) != aws.ToBool(desired.DeletionProtection) {
		if _, err := p.dynamodbClient.UpdateTable(ctx, &dynamodb.UpdateTableInput{
			TableName:                 &state.Name,
			DeletionProtectionEnabled: aws.Bool(aws.ToBool(desired.DeletionProtection)),
		}); err != nil {
			return nil, fmt.Errorf("failed to update table deletion protection: %w", err)
		}
	}
	if err := p.setTableTTL(ctx, state.Name, prior.TTLAttribute, desired.TTLAttribute); err != nil {
		return nil, err
	}
	if aws.ToBool(prior.PointInTimeRecovery) != aws.ToBool(desired.PointInTimeRecovery) {
		if err := p.setTableBackups(ctx, state.Name, desired.PointInTimeRecovery); err != nil {
			return nil, err
		}
	}
	set, remove := tagChanges(prior.Tags, desired.Tags)
	if len(set) > 0 {
		if _, err := p.dynamodbClient.TagResource(ctx, &dynamodb.TagResourceInput{ResourceArn: &state.ARN,
			Tags: tagList(set, func(k, v string) dynamodbtypes.Tag {
				return dynamodbtypes.Tag{Key: aws.String(k), Value: aws.String(v)}
			})}); err != nil {
			return nil, fmt.Errorf("failed to tag table: %w", err)
		}
	}
	if len(remove) > 0 {
		if _, err := p.dynamodbClient.UntagResource(ctx, &dynamodb.UntagResourceInput{ResourceArn: &state.ARN, TagKeys: remove}); err != nil {
			return nil, fmt.Errorf("failed to untag table: %w", err)
		}
	}
	return unchanged(req)
}

func equalInt64(a, b *int64) bool {
	return (a == nil) == (b == nil) && (a == nil || *a == *b)
}

func (p *Provider) updateLogGroup(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired LogGroupConfig
	var state LogGroupState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	var err error
	if desired.RetentionInDays > 0 {
		_, err = p.cloudwatchlogsClient.PutRetentionPolicy(ctx, &cloudwatchlogs.PutRetentionPolicyInput{
			LogGroupName:    &state.LogGroupName,
			RetentionInDays: aws.Int32(int32(desired.RetentionInDays)),
		})
	} else {
		_, err = p.cloudwatchlogsClient.DeleteRetentionPolicy(ctx, &cloudwatchlogs.DeleteRetentionPolicyInput{
			LogGroupName: &state.LogGroupName,
		})
	}
	if err != nil {
		return nil, fmt.Errorf("failed to update log group retention: %w", err)
	}
	return unchanged(req)
}

func (p *Provider) updateDBInstance(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	var prior, desired DBInstanceConfig
	var state DBInstanceState
	if err := decodeUpdate(req, &prior, &desired, &state); err != nil {
		return nil, err
	}
	input := &rds.ModifyDBInstanceInput{
		DBInstanceIdentifier: &state.Identifier,
		ApplyImmediately:     aws.Bool(true),
	}
	modify := false
	if prior.InstanceClass != desired.InstanceClass {
		input.DBInstanceClass = &desired.InstanceClass
		modify = true
	}
	if prior.AllocatedStorage != desired.AllocatedStorage {
		input.AllocatedStorage = aws.Int32(int32(desired.AllocatedStorage))
		modify = true
	}
	if prior.MasterUserPassword != desired.MasterUserPassword {
		input.MasterUserPassword = &desired.MasterUserPassword
		modify = true
	}
	// A setting removed from the configuration goes back to AWS's default.
	boolSetting := func(prior, desired *bool, set func(*bool)) {
		if aws.ToBool(prior) != aws.ToBool(desired) {
			set(aws.Bool(aws.ToBool(desired)))
			modify = true
		}
	}
	boolSetting(prior.MultiAZ, desired.MultiAZ, func(b *bool) { input.MultiAZ = b })
	boolSetting(prior.DeletionProtection, desired.DeletionProtection, func(b *bool) { input.DeletionProtection = b })
	boolSetting(prior.PubliclyAccessible, desired.PubliclyAccessible, func(b *bool) { input.PubliclyAccessible = b })
	if !equalInt32(prior.BackupRetentionPeriod, desired.BackupRetentionPeriod) {
		input.BackupRetentionPeriod = desired.BackupRetentionPeriod
		if input.BackupRetentionPeriod == nil {
			input.BackupRetentionPeriod = aws.Int32(1)
		}
		modify = true
	}
	if modify {
		if _, err := p.rdsClient.ModifyDBInstance(ctx, input); err != nil {
			return nil, fmt.Errorf("failed to modify DB instance: %w", err)
		}
	}
	set, remove := tagChanges(prior.Tags, desired.Tags)
	if len(set) > 0 {
		if _, err := p.rdsClient.AddTagsToResource(ctx, &rds.AddTagsToResourceInput{ResourceName: &state.ARN,
			Tags: tagList(set, func(k, v string) rdstypes.Tag { return rdstypes.Tag{Key: aws.String(k), Value: aws.String(v)} })}); err != nil {
			return nil, fmt.Errorf("failed to tag DB instance: %w", err)
		}
	}
	if len(remove) > 0 {
		if _, err := p.rdsClient.RemoveTagsFromResource(ctx, &rds.RemoveTagsFromResourceInput{ResourceName: &state.ARN, TagKeys: remove}); err != nil {
			return nil, fmt.Errorf("failed to untag DB instance: %w", err)
		}
	}
	return unchanged(req)
}

// ec2TagUpdater changes the tags of an EC2 resource in place. idKey names the
// state attribute holding the resource ID.
func ec2TagUpdater(idKey string) inPlaceUpdater {
	return inPlaceUpdater{
		attrs: attrSet("tags"),
		update: func(p *Provider, ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
			var prior, desired struct {
				Tags map[string]string `json:"tags"`
			}
			if len(req.PriorInputsJson) > 0 {
				if err := json.Unmarshal(req.PriorInputsJson, &prior); err != nil {
					return nil, fmt.Errorf("failed to unmarshal prior inputs: %w", err)
				}
			}
			if err := json.Unmarshal(req.DesiredConfigJson, &desired); err != nil {
				return nil, fmt.Errorf("failed to unmarshal desired: %w", err)
			}
			var state map[string]any
			if err := json.Unmarshal(req.PriorStateJson, &state); err != nil {
				return nil, fmt.Errorf("failed to unmarshal prior state: %w", err)
			}
			id, _ := state[idKey].(string)
			if id == "" {
				return nil, fmt.Errorf("no %s recorded in state; can't update tags", idKey)
			}
			set, remove := tagChanges(prior.Tags, desired.Tags)
			if len(set) > 0 {
				var tags []ec2types.Tag
				for _, k := range sortedTagKeys(set) {
					tags = append(tags, ec2types.Tag{Key: aws.String(k), Value: aws.String(set[k])})
				}
				if _, err := p.ec2Client.CreateTags(ctx, &ec2.CreateTagsInput{Resources: []string{id}, Tags: tags}); err != nil {
					return nil, fmt.Errorf("failed to tag %s: %w", id, err)
				}
			}
			if len(remove) > 0 {
				var tags []ec2types.Tag
				for _, k := range remove {
					tags = append(tags, ec2types.Tag{Key: aws.String(k)})
				}
				if _, err := p.ec2Client.DeleteTags(ctx, &ec2.DeleteTagsInput{Resources: []string{id}, Tags: tags}); err != nil {
					return nil, fmt.Errorf("failed to untag %s: %w", id, err)
				}
			}
			return unchanged(req)
		},
	}
}

func sortedTagKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
