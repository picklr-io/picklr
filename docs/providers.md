# Providers

Providers are the bridge between Picklr and infrastructure APIs. Each provider implements the `ProviderServer` gRPC interface to manage resources of a specific platform.

## Provider Interface

Every provider implements these operations:

| Method | Description |
|--------|-------------|
| `GetSchema` | Returns the provider's PKL schema |
| `Configure` | Initializes the provider with credentials and region |
| `Plan` | Compares desired vs. prior state, returns the planned action |
| `Apply` | Executes a create, update, or replace operation |
| `Read` | Refreshes resource state from the real infrastructure |
| `Delete` | Removes a resource |

## Resource Type Naming

Resource types follow a namespaced format:

```
<provider>:<Service>.<Resource>
```

Examples:
- `aws:S3.Bucket`
- `aws:EC2.Instance`
- `aws:IAM.Role`
- `aws:Lambda.Function`
- `docker_container`
- `null_resource`

## AWS Provider

The AWS provider supports a wide range of services. It uses the AWS SDK for Go v2 and authenticates using the standard AWS credential chain (environment variables, shared credentials file, IAM roles, etc.).

### Supported Resources

| Service | Resource Types |
|---------|---------------|
| **S3** | `aws:S3.Bucket`, `aws:S3.BucketObject`, `aws:S3.BucketPolicy` |
| **EC2** | `aws:EC2.Instance`, `aws:EC2.Vpc`, `aws:EC2.Subnet`, `aws:EC2.SecurityGroup`, `aws:EC2.InternetGateway`, `aws:EC2.RouteTable`, `aws:EC2.ElasticIP`, `aws:EC2.NatGateway`, `aws:EC2.KeyPair` |
| **IAM** | `aws:IAM.Role`, `aws:IAM.Policy`, `aws:IAM.InstanceProfile` |
| **Lambda** | `aws:Lambda.Function` |
| **RDS** | `aws:RDS.Instance`, `aws:RDS.SubnetGroup` |
| **ECS** | `aws:ECS.Cluster`, `aws:ECS.TaskDefinition`, `aws:ECS.Service` |
| **ELB** | `aws:ELB.LoadBalancer`, `aws:ELB.TargetGroup`, `aws:ELB.Listener` |
| **DynamoDB** | `aws:DynamoDB.Table` |
| **SNS** | `aws:SNS.Topic` |
| **SQS** | `aws:SQS.Queue` |
| **CloudWatch** | `aws:CloudWatch.LogGroup`, `aws:CloudWatch.Alarm` |
| **Route53** | `aws:Route53.HostedZone`, `aws:Route53.Record` |
| **CloudFront** | `aws:CloudFront.Distribution` |
| **ECR** | `aws:ECR.Repository` |
| **KMS** | `aws:KMS.Key` |
| **SecretsManager** | `aws:SecretsManager.Secret` |
| **ACM** | `aws:ACM.Certificate` |
| **EFS** | `aws:EFS.FileSystem` |
| **StepFunctions** | `aws:SFN.StateMachine` |
| **Glue** | `aws:Glue.CatalogDatabase`, `aws:Glue.Crawler`, `aws:Glue.Job`, `aws:Glue.Trigger` |
| **Redshift** | `aws:Redshift.Cluster`, `aws:Redshift.SubnetGroup` |

### Configuration

Provider settings go in the `aws` block next to the resources:

```pkl
aws {
  region = "eu-west-1"     // otherwise AWS_REGION / shared config, then us-east-1
  profile = "staging"      // a profile from ~/.aws/config
  // endpoint = "http://localhost:5000"  // an emulator such as moto or LocalStack
  // accessKey = read("env:EMULATOR_KEY")
  // secretKey = read("env:EMULATOR_SECRET")
  // sharedCredentialsFile = "/path/to/credentials"
}
```

| Setting | Description |
|---------|-------------|
| `region` | AWS region. Falls back to `AWS_REGION`/`AWS_DEFAULT_REGION`, the shared config file, then `us-east-1`. |
| `profile` | Named profile from the shared config. |
| `endpoint` | Base URL for every AWS service, for emulators. S3 switches to path-style addressing. |
| `accessKey` / `secretKey` | Static credentials. Prefer `read("env:...")` over literals. |
| `sharedCredentialsFile` | Alternative shared credentials file. |

Without explicit credentials the standard SDK chain applies (environment variables, shared credentials, SSO, instance or task roles). The settings are saved in state, so `destroy`, `refresh` and `import` use the same account and region.

#### More than one region or account

`providerAliases` adds other configurations of the provider. A resource or data source picks one with `providerAlias`; settings an alias leaves unset come from the `aws` block:

```pkl
aws {
  region = "eu-west-1"
  providerAliases {
    ["us"] { region = "us-east-1" }                 // e.g. ACM certificates for CloudFront
    ["audit"] { region = "eu-west-1"; profile = "audit" }
  }
  certificates {
    new ACM.Certificate { name = "site"; domainName = "example.com"; providerAlias = "us" }
  }
}
```

Each alias is its own provider instance, keyed `aws.<alias>` in the configuration's `providers` and in state, so `destroy` and `refresh` use the same settings. A resource whose alias has no settings is refused by `validate` and `plan`. Any provider can have aliases: give the settings under `providers { ["<provider>.<alias>"] { ... } }`.

Changing a resource's `providerAlias` (or removing it) replaces the resource: the old one is destroyed through the configuration state recorded and the new one created through the new configuration, and the plan says why (`because its provider configuration changes (aws.west -> aws)`). When both configurations reach the same resource, for instance after renaming an alias, run `picklr state replace-provider aws.old aws.new` first so state follows without a replacement.

### DynamoDB tables

A table's `billingMode`, `readCapacity` and `writeCapacity` (for `PROVISIONED` billing), `ttlAttribute`, `pointInTimeRecovery`, `deletionProtection` and `tags` all change in place; only the name, attributes and key schema force a new table. With `deletionProtection = true`, turn it off (and apply) before destroying the table.

```pkl
new DynamoDB.Table {
  name = "jobs"
  tableName = "jobs"
  attributes { new DynamoDB.AttributeDefinition { name = "id"; type = "S" } }
  keySchema { new DynamoDB.KeySchemaElement { name = "id"; type = "HASH" } }
  billingMode = "PROVISIONED"
  readCapacity = 10
  writeCapacity = 5
  ttlAttribute = "expiresAt"
  pointInTimeRecovery = true
}
```

### RDS instances

An instance's `instanceClass`, `allocatedStorage`, `masterUserPassword`, `backupRetentionPeriod`, `multiAz`, `deletionProtection`, `publiclyAccessible` and `tags` change in place (`ModifyDBInstance` with immediate apply); the identifier, engine and master username force a new instance. With `deletionProtection = true`, turn it off (and apply) before destroying the instance.

### Security groups

Adding or removing `ingress` or `egress` rules changes the group in place: Picklr opens the new rules before closing the old ones, so the group and everything attached to it stay put. Leaving `egress` unset keeps the allow-all rule AWS adds to every group; setting it replaces that rule. A rule opened outside Picklr shows up as drift on `picklr refresh`, and the next apply closes it. The name, description and VPC force a new group.

### DNS records and load balancer routing

A record's `ttl`, `records` and `alias` change in place, as do a listener's `port`, `protocol` and `defaultActions` (so moving traffic to another target group keeps the listener), and a target group's health check settings. The record's name, type and zone, and the target group's name, port, protocol and VPC, force a replacement.

```pkl
new ELBv2.TargetGroup {
  name = "web"
  port = 80
  protocol = "HTTP"
  vpcId = "ptr://aws:EC2.Vpc/main/id"
  healthCheckPath = "/ready"
  healthCheckIntervalSeconds = 10
  healthyThresholdCount = 3
  matcher = "200-299"
}
```

### Parameters and secrets

An SSM parameter's `value`, `description`, `tier`, type, KMS key and tags change in place (`PutParameter` with overwrite; a tag-only change leaves the value and its version alone). A secret's `description` and `kmsKeyId` change in place, and a new `secretString` on a `SecretVersion` stores a new version of the secret rather than recreating anything. Refresh reads parameter values and secret descriptions back, so edits made in the console show as drift.

### EC2 instance type

Changing an instance's `instanceType` resizes it in place: Picklr stops the instance, changes its type and starts it again, so it keeps its ID, volumes and private address (expect a short outage). An instance that was already stopped stays stopped. Tag changes alone don't stop it. The AMI still forces a new instance.

### Kinesis streams

A stream's `shardCount`, `retentionPeriodHours` and capacity mode (`streamModeDetails { ["StreamMode"] = "ON_DEMAND" }` or `PROVISIONED`) change in place, so producers and consumers keep the same stream and its data. Resharding is uniform, and Kinesis limits one change to between half and double the open shards, so a bigger jump needs several applies. Picklr waits for the stream to be `ACTIVE` before each change. Only the stream name forces a new stream.

### EBS volumes and subnets

Growing a volume's `size` or changing its `volumeType` modifies it in place (`ModifyVolume`), so it stays attached and keeps its data while AWS optimizes it. AWS allows one modification per volume every six hours, so a second change within that window fails until it passes. Volumes can't shrink: a smaller `size` replaces the volume, which loses its data. A subnet's `mapPublicIpOnLaunch` changes in place too; its CIDR block, VPC and availability zone force a new subnet.

### CloudFront distributions

A distribution's `enabled`, `priceClass`, `origins`, `defaultCacheBehavior` and `orderedCacheBehaviors` change in place, so it keeps its ID and `*.cloudfront.net` domain name (and any DNS records pointing at it). Picklr applies the change to the distribution's current configuration, keeping settings it doesn't manage, and CloudFront then deploys it to the edge in the background, which can take several minutes. Destroying an enabled distribution disables it and waits for that to deploy before deleting it.

### Cognito

A user pool's `passwordPolicy`, `allowUserSelfSignUp`, `autoVerifiedAttributes`, `mfaConfiguration` and `emailConfiguration` change in place, so its users, their passwords and the pool ID survive. An app client's name, OAuth flows and scopes, callback and logout URLs, identity providers, auth flows and token validity change in place too, keeping its client ID and secret. An identity pool's name, `allowUnauthenticatedIdentities` and `cognitoIdentityProviders` change in place, keeping its identities. Cognito's update calls reset any setting they aren't given, so Picklr starts from the live resource and keeps settings it doesn't manage (Lambda triggers, message templates, token units, ...). A pool's schema attributes and a client's `generateSecret` still force a replacement.

### OpenSearch domains

A domain's `clusterConfig` (instance type and count, dedicated masters, zone awareness) and `ebsOptions` (volume size, type, IOPS) change in place, keeping its data and endpoint. Picklr lays the keys you set over the domain's live settings, so settings you leave out keep their values. OpenSearch applies the change with a blue/green deployment that can take a while on large domains. The domain name and engine version force a new domain.

### SNS subscriptions

A subscription's `filterPolicy`, `filterPolicyScope`, `rawMessageDelivery` and `redrivePolicy` are set when it is created and change in place afterwards, so the endpoint doesn't need to confirm again. Removing `filterPolicy` delivers every message again. The topic, protocol and endpoint force a new subscription.

```pkl
new SNS.Subscription {
  name = "billing"
  topicArn = "ptr://aws:SNS.Topic/orders/arn"
  protocol = "sqs"
  endpoint = "ptr://aws:SQS.Queue/billing/arn"
  filterPolicy = #"{"region":["eu"]}"#
  rawMessageDelivery = true
}
```

### HTTP APIs

An API Gateway v2 API's `apiName`, `description`, `corsConfiguration` and `disableExecuteApiEndpoint` change in place, so it keeps its ID, its `execute-api` URL, and its routes, integrations and stages. Removing `corsConfiguration` deletes the API's CORS settings. The protocol type forces a new API.

### Redshift clusters

Changing a cluster's `nodeType`, `numberOfNodes` or `clusterType` resizes it in place with `ModifyCluster`, keeping its data and endpoint; Redshift keeps the cluster read-only while the resize runs. `masterUserPassword` changes in place too. Picklr waits for the cluster to be available before each change. The identifier, database name, master user name and subnet group force a new cluster.

### EFS lifecycle policies

`transitionToIa` and `transitionToArchive` (e.g. `"AFTER_30_DAYS"`) move files nobody has read for that long to cheaper storage classes, and `transitionToPrimaryStorageClass = "AFTER_1_ACCESS"` moves them back when they are read. They are set when the file system is created and change in place afterwards, keeping its data and mount targets. Removing them stops the transitions.

### WAF web ACLs

A web ACL's `description`, `defaultAction`, `rules`, `cloudWatchMetricsEnabled`, `metricName` and `sampledRequestsEnabled` change in place with `UpdateWebACL`, so it keeps its ID and ARN and stays associated with its resources. Picklr reads the current lock token before each change and before deleting, so a change made outside Picklr doesn't stop either. The name and scope force a new web ACL.

### WAF IP sets

An IP set's `addresses` and `description` change in place with `UpdateIPSet`, so rules that use the set see the new addresses at once and the set keeps its ID and ARN. Deleting an IP set or rule group reads the current lock token, like web ACLs. The name, scope and IP address version force a new set.

### CloudTrail trails

A new trail starts logging right away (CreateTrail on its own doesn't); set `enableLogging = false` to keep it, or stop it, from recording events. Its `s3BucketName`, `s3KeyPrefix`, `includeGlobalServiceEvents`, `isMultiRegionTrail`, `enableLogFileValidation`, CloudWatch Logs settings, `kmsKeyId` and `isOrganizationTrail` change in place with `UpdateTrail`, so it keeps its ARN. Removing the prefix, CloudWatch Logs settings or KMS key clears them. The trail name forces a new trail.

### Aurora clusters

An RDS cluster's `backupRetentionPeriod`, `preferredBackupWindow`, `preferredMaintenanceWindow`, `deletionProtection` and `masterUserPassword` are set when it is created and change in place with `ModifyDBCluster`, applied immediately, so the cluster keeps its data and endpoints. Removing `backupRetentionPeriod` goes back to one day and removing `deletionProtection` turns it off; a removed window stays as it is. Set `deletionProtection = false` and apply before destroying a protected cluster. The identifier, engine, master user name, database name and subnet group force a new cluster.

### Route53 health checks

A health check's `ipAddress`, `fullyQualifiedDomainName`, `port`, `resourcePath` and `failureThreshold` change in place with `UpdateHealthCheck`, so it keeps its ID and the records and alarms that use it keep working. Removing the domain name or path resets it; removing the IP address or port, or changing the type, forces a new health check.

### KMS aliases and secret policies

Changing a KMS alias's `targetKeyId` points the alias at the new key with `UpdateAlias`, so callers that encrypt with the alias use the new key from then on (data encrypted under the old key still decrypts with it). Picklr records the key it applied, so drift is detected even when the target is a `ptr://` reference. A secret policy's `resourcePolicy` and `blockPublicPolicy` change in place with `PutResourcePolicy`. The alias name and the secret force new resources.

### S3 bucket policies, lifecycle rules and notifications

A bucket policy's `policy`, a bucket lifecycle's `rules` and a bucket notification's `lambdaFunctionConfigurations` change in place with the same `Put` call that creates them, which replaces the whole configuration, so there's no moment without a policy, rules or notifications as there was when Picklr deleted and recreated them. The bucket forces a new resource. A policy or notification configuration deleted outside Picklr reads as deleted, and the next apply creates it again.

### Load balancers

A load balancer's `subnets` and `securityGroups` change in place with `SetSubnets` and `SetSecurityGroups`, and the new `idleTimeoutSeconds` and `deletionProtection` settings with `ModifyLoadBalancerAttributes`, so it keeps its ARN and DNS name and the listeners and records that use it keep working. Removing `idleTimeoutSeconds` goes back to 60 seconds and removing `deletionProtection` turns it off; set `deletionProtection = false` and apply before destroying a protected load balancer. The name, type and scheme force a new load balancer.

### Listener rules

A listener rule's `conditions` and `actions` change in place with `ModifyRule`, and its `priority` with `SetRulePriorities`, so it keeps its ARN. Conditions compare by field and values, whether the configuration lists `values` or a `pathPatternConfig`/`hostHeaderConfig`. The listener forces a new rule.

### EventBridge targets

A target's `arn` and the new `input` setting (constant JSON passed instead of the matched event) change in place with `PutTargets`, which replaces the target with the same `id`. A new `id` or rule replaces the target: the old one is removed from the rule.

### Launch templates and VPC endpoints

Changing a launch template's settings saves them as a new version and makes it the default, so the template keeps its ID and name and Auto Scaling groups that launch its default version pick up the change (earlier versions stay for rollback). A VPC endpoint's `routeTableIds`, `subnetIds`, `securityGroupIds` and the new `policy` change in place with `ModifyVpcEndpoint`, which adds and removes only what differs from the live endpoint; removing `policy` resets it to AWS's full-access default. The template name, and the endpoint's VPC, service and type, force new resources.

### RDS parameter and subnet groups

A DB parameter group's `parameters` change in place: changed values and apply methods are set with `ModifyDBParameterGroup` (20 per call), and parameters removed from the configuration go back to the family's defaults with `ResetDBParameterGroup`, so instances using the group keep it. A DB subnet group's `subnetIds` and the new `description` (defaulting to the group's name, as before) change in place with `ModifyDBSubnetGroup`. The name and family force new groups.

### VPC DNS settings and network ACL entries

The new VPC settings `enableDnsSupport` and `enableDnsHostnames` change in place with `ModifyVpcAttribute` (support is turned on before hostnames and off after them, since hostnames need it); removing one returns it to AWS's default (support on, hostnames off). A network ACL's `ingress` and `egress` entries change in place against the live ACL: entries are matched by rule number, then created, replaced or deleted, so the ACL keeps its ID and subnet associations. Protocol names (`tcp`, `udp`, `icmp`, `all`) match the numbers AWS reports. The VPC's CIDR block and the ACL's VPC force new resources.

### REST APIs, hosted zones and Glue databases

A REST API's `description` changes in place with `UpdateRestApi`, a hosted zone's new `comment` with `UpdateHostedZoneComment`, and a Glue catalog database's `description` and `locationUri` with `UpdateDatabase`. Each one's `name` is also its Picklr name, so a new name is a new resource.

### WAF rule groups

A rule group's `description`, `metricName`, `cloudWatchMetricsEnabled` and `sampledRequestsEnabled` change in place with `UpdateRuleGroup`, after reading a fresh lock token. Picklr doesn't manage a rule group's rules, so the update sends the live rules back unchanged. The name, scope and capacity force a new rule group.

### Route table routes

A route table's `routes` change in place against the live table: routes are matched by destination, then created, replaced (a new gateway or NAT gateway) or deleted, so the table keeps its ID and subnet associations. The VPC's local route and propagated routes are left alone. Creating a table now fails when a route can't be added, instead of skipping it. State records the routes applied with references resolved, so refresh reports drift on routes even when the configured gateways are `ptr://` references. The VPC forces a new table.

### Transit gateways

A transit gateway's `description` and the new options `dnsSupport`, `vpnEcmpSupport`, `autoAcceptSharedAttachments`, `defaultRouteTableAssociation` and `defaultRouteTablePropagation` change in place with `ModifyTransitGateway`. An option that isn't set keeps AWS's default, and removing one returns it to that default.

### HTTP API routes and integrations

A route's `routeKey`, target, `authorizationType`, `authorizerId` and `operationName` change in place with `UpdateRoute`. Routes gain `integrationId`, which sets the target to `integrations/<id>` and can be a reference such as `ptr://aws:APIGatewayV2.Integration/<name>/integrationId`, so a route can point at an integration Picklr creates. State records the applied target, so refresh reports drift on it even when it is a reference. An integration's `integrationUri`, `integrationMethod`, `passthroughBehavior`, connection, `payloadFormatVersion` and `timeoutInMillis` change in place with `UpdateIntegration`. The API forces new routes and integrations, and the type forces a new integration.

### EKS node groups

A node group's `scalingConfig` and `labels` change in place with `UpdateNodegroupConfig`, after waiting for the node group to be `ACTIVE` (EKS runs one update at a time). Only labels that differ from the live node group are added, changed or removed. Instance types, AMI type, capacity type, disk size, subnets and the role force a new node group.

### EKS clusters

A cluster's `endpointPublicAccess` and `endpointPrivateAccess` and its control plane logging change in place with `UpdateClusterConfig`, one update at a time after waiting for the cluster to be `ACTIVE`. Clusters gain `enabledLogTypes` (`api`, `audit`, `authenticator`, `controllerManager`, `scheduler`): the listed types are sent to CloudWatch Logs and the rest are turned off. Subnets, security groups, the role, encryption and network settings force a new cluster.

### CodePipeline pipelines

A pipeline's `roleArn`, `artifactStore` and `stages` change in place with `UpdatePipeline`, so its execution history is kept. Only the name forces a new pipeline. Refresh compares the live role, artifact store and stages with the recorded configuration, skipping any that hold a `ptr://` reference.

### VPC peering options and IAM user paths

Peering connections gain `requesterAllowRemoteVpcDnsResolution` and `accepterAllowRemoteVpcDnsResolution`, which let each VPC resolve the other's private DNS names. They are set with `ModifyVpcPeeringConnectionOptions` once the connection is accepted, change in place, and are left alone when unset. An IAM user's `path` changes in place with `UpdateUser`, keeping its access keys, groups and policies.

### ECS clusters

Clusters gain `containerInsights` (`enabled`, `enhanced` or `disabled`), `capacityProviders` and `defaultCapacityProviderStrategy` (each item a `capacityProvider` with a `weight` and `base`). Container Insights changes in place with `UpdateCluster`, and the providers and strategy with `PutClusterCapacityProviders`, so the cluster keeps its services and tasks. Removing `containerInsights` leaves the setting as it is; removing the providers clears them.

### Transit gateway VPC attachments

An attachment's `subnetIds` change in place with `ModifyTransitGatewayVpcAttachment`: subnets are added and removed against the live attachment. Attachments gain `dnsSupport`, `ipv6Support` and `applianceModeSupport`, set on create, changed in place and left alone when unset. State records the applied subnets, so refresh reports drift on them even when they are `ptr://` references. The transit gateway and VPC force a new attachment.

### AppConfig applications and configuration profiles

Applications gain `description`, which changes in place with `UpdateApplication` (removing it clears it). Configuration profiles gain `description` and `retrievalRoleArn`, which change in place with `UpdateConfigurationProfile`. AppConfig can't clear a retrieval role, so removing it forces a new profile. Names and the profile's location force new resources.

### IAM instance profiles

A new `role` for an instance profile is swapped in place: Picklr removes the other roles and adds the new one, so instances using the profile keep it. State records the applied role, so refresh reports a role swapped outside Picklr as drift even when `role` is a `ptr://` reference.

### EFS mount targets

A mount target's `securityGroups` change in place with `ModifyMountTargetSecurityGroups`, so it keeps its IP address and the clients mounted through it. EFS needs at least one group, so removing them all forces a new mount target. State records the applied groups, so refresh reports drift on them even when they are `ptr://` references. The file system, subnet and IP address force a new mount target.

### Internet gateways

Changing, adding or removing an internet gateway's `vpcId` moves it in place: Picklr detaches it from its old VPC and attaches it to the new one, so it keeps its ID. State records the applied VPC, so refresh reports a gateway detached or moved outside Picklr as drift even when `vpcId` is a `ptr://` reference.

### VPN gateways

Changing, adding or removing a VPN gateway's `vpcId` moves it in place, keeping its ID and the VPN connections that use it. Picklr detaches it, waits for the detachment to finish, then attaches it to the new VPC. Destroy detaches a gateway before deleting it. State records the applied VPC, so refresh reports a gateway detached or moved outside Picklr as drift even when `vpcId` is a reference.

### Service-linked roles

A service-linked role's `description` changes in place with `UpdateRoleDescription`, and removing it clears the description. Replacing the role would mean deleting it, which is slow and fails while the service still uses the role. The service name and custom suffix force a new role.

### ElastiCache replication groups

A replication group's description, `nodeType`, `engineVersion`, `automaticFailoverEnabled`, `multiAzEnabled`, `snapshotRetentionLimit`, `snapshotWindow`, `parameterGroupName` and `securityGroupIds` change in place with `ModifyReplicationGroup`, applied immediately, so the group keeps its endpoint and data. ElastiCache can't unset a parameter group, engine version, snapshot window or security groups, so removing one leaves it as it is. The number of cache clusters, port, subnet group and encryption settings force a new group.

### IAM policy attachments

Changing a policy attachment's `users`, `roles` or `groups` updates it in place. Picklr attaches the policy to new members and detaches it from removed ones, diffed against the live attachments, so members that stay keep the policy throughout. An attachment is exclusive: the policy ends up attached to exactly the listed members, and refresh reports members attached or detached outside Picklr as drift. Refresh compares with the applied members in state, so references are checked too. The policy forces a new attachment, and an attachment is gone once its policy is.

### Rolling out task definitions and layers

Task definition revisions and Lambda layer versions can't change, so changing one registers a new revision or publishes a new version (a replacement). A service whose `taskDefinition` or a function whose `layers` reference it (`ptr://aws:ECS.TaskDefinition/web/arn`, `ptr://aws:Lambda.Layer/deps/arn`) is planned again with the reference known after apply, and updates in place to the new revision or version. Lambda functions gain `layers`, which change in place with UpdateFunctionConfiguration (an empty list removes them all); refresh reports layers changed outside Picklr when they are given as ARNs.

### Elastic IPs

An Elastic IP can be associated with an instance (`instanceId`) or a network interface (`networkInterfaceId`). Changing either moves the address in place with AssociateAddress (allowing reassociation), so the public IP stays the same; removing both disassociates it. Destroy disassociates the address before releasing it. Refresh reports an address moved or disassociated outside Picklr as drift, comparing with the applied association in state when the configuration references the instance. Tags are now set when the address is allocated.

### IAM policies and KMS keys

Editing a managed policy's `policy` document publishes it as the policy's new default version, so it stays attached to its roles, users and groups. IAM keeps five versions, so Picklr deletes the oldest non-default one when it needs room, and removes old versions before destroying the policy. A KMS key's `description`, `policy`, `enabled` and `enableKeyRotation` change in place (replacing a key would strand everything encrypted with it). KMS only changes rotation on an enabled key, so Picklr enables a key before changing rotation and disables it last.

### ECR repositories

A repository's `imageTagMutability`, `scanOnPush`, `lifecyclePolicy` and `tags` change in place, so its images are kept. Removing `lifecyclePolicy` deletes the policy. Only the repository name forces a new repository, and replacing or destroying a repository deletes its images.

```pkl
new ECR.Repository {
  name = "app"
  repositoryName = "app"
  imageTagMutability = "IMMUTABLE"
  scanOnPush = true
  lifecyclePolicy = #"{"rules":[{"rulePriority":1,"selection":{"tagStatus":"untagged","countType":"sinceImagePushed","countUnit":"days","countNumber":14},"action":{"type":"expire"}}]}"#
}
```

### Schedules and workflows

An EventBridge rule's `scheduleExpression`, `eventPattern`, `description` and `state` change in place and keep its targets. Set `state = "DISABLED"` to pause a schedule without deleting it. A Step Functions state machine's `definition`, `roleArn` and tags change in place, keeping its ARN and execution history. The machine's name and type force a new one.

### Lambda code

Give a function's deployment package with `read()`:

```pkl
new Lambda.Function {
  name = "api"
  functionName = "api"
  runtime = "nodejs20.x"
  handler = "index.handler"
  role = "ptr://aws:IAM.Role/api/arn"
  code = read("build/api.zip")
}
```

The path resolves next to the configuration file, and picklr records the zip's SHA-256, so a rebuilt zip plans an in-place update that redeploys the code. A plain string still works, as a path relative to the working directory, but changes to that file are not detected.

A function can also set `description`, `memorySize` (MB), `timeoutSeconds`, `environment` and `tags`. All of them, like the runtime, handler, role and code, change in place without recreating the function; removing `memorySize` or `timeoutSeconds` puts back AWS's defaults (128 MB, 3 seconds). The setting is called `timeoutSeconds` because `timeout` on any resource is how long picklr waits for its apply.

```pkl
new Lambda.Function {
  // ...
  memorySize = 512
  timeoutSeconds = 30
  environment { ["LOG_LEVEL"] = "info" }
}
```

### PKL Schema Example

```pkl
import "picklr:/aws/S3.pkl"
import "picklr:/aws/EC2.pkl"

aws {
  buckets = new Listing {
    new S3.Bucket {
      name = "app-assets"
      bucket = "my-company-assets"
      acl = "private"
      versioning = true
      forceDestroy = false  // set to true to delete the objects with the bucket
      tags { ["team"] = "web" }
    }
  }

  instances = new Listing {
    new EC2.Instance {
      name = "web-server"
      ami = "ami-0abcdef1234567890"
      instanceType = "t3.micro"
      subnetId = ptr("aws:EC2.Subnet/public-1/id")
      securityGroupIds = new Listing { ptr("aws:EC2.SecurityGroup/web-sg/id") }
      tags {
        ["Name"] = "web-server"
        ["Environment"] = "production"
      }
    }
  }
}
```

### AWS data sources

`picklr:/aws/Data.pkl` has lookups to list under `data` (see [data sources](configuration.md#data-sources)):

| Class | Settings | Attributes |
|-------|----------|------------|
| `CallerIdentity` | none | `account_id`, `arn`, `user_id`, `region` |
| `AvailabilityZones` | `state` | `names`, `zone_ids` (sorted) |
| `Vpc` | `id`, `default`, `tags` (exactly one VPC must match) | `id`, `cidr_block`, `is_default`, `tags` |
| `Subnets` | `vpcId`, `tags` | `ids` (sorted), `cidr_blocks` |
| `Ami` | `owners`, `namePattern`, `architecture` | `id`, `name`, `creation_date`, `architecture`, `owner_id` of the most recent match |
| `SsmParameter` | `parameterName`, `withDecryption` (default true) | `value`, `type`, `version`, `arn` |
| `Bucket` | `bucket` | `id`, `arn`, `region`, `bucket_domain_name` |

```pkl
import "picklr:/aws/Data.pkl"
import "picklr:/aws/EC2.pkl"

local vpc = new Data.Vpc { name = "default"; default = true }
local amazonLinux = new Data.Ami { name = "al2023"; owners { "amazon" }; namePattern = "al2023-ami-*" }

data { vpc; amazonLinux }

aws {
  securityGroups { new EC2.SecurityGroup { name = "web"; vpcId = vpc.output("id") } }
  instances { new EC2.Instance { name = "web"; ami = amazonLinux.output("id"); instanceType = "t3.micro" } }
}
```

Data sources are read on every plan, so planning needs AWS credentials.

## Docker Provider

The Docker provider manages containers, networks, volumes, and images on a Docker daemon.

### Supported Resources

| Resource Type | Description |
|--------------|-------------|
| `docker_container` | Docker containers (the image is pulled only when it isn't present locally, as with `docker run`) |
| `docker_network` | Docker networks |
| `docker_volume` | Docker volumes |
| `docker_image` | Docker images |
| `docker_tag` | Another name for an existing image (`tags` block) |

### Example

```pkl
amends "picklr:/Config.pkl"

docker {
  containers {
    ["nginx"] {
      image = "nginx:latest"
      ports { ["8080"] = 80 }
      restart = "unless-stopped"
      memory = 256.mb
      cpus = 0.5
    }
  }
}
```

A container's `restart` policy and its `memory` and `cpus` limits change in place on the running container; removing a limit, or changing anything else, replaces the container.

After starting a container, apply checks that its process is still running and fails with its exit code and last lines of output when it isn't, removing the container so the next apply can try again. Set `mustRun = false` for a container meant to run once and exit. With `wait = true` apply waits (up to `waitTimeout`, default 60 seconds) until the container's `healthcheck` reports healthy, or, without a healthcheck, until it runs, so resources that depend on it are created only once it works:

```pkl
["api"] {
  image = "my-api:1.4"
  healthcheck { test { "CMD"; "wget"; "-q"; "-O-"; "http://localhost:8080/health" }; interval = "2s" }
  wait = true
  waitTimeout = 2.min
}
```

`refresh` (and `plan --refresh`) report a container that was stopped or crashed outside Picklr, unless it has `mustRun = false`: state records `running = false`, so the next apply replaces the container and it runs again.

A healthcheck's `startInterval` (Docker 25 or later) checks more often during
`startPeriod`, so `wait` finishes sooner without checking a running service
every second: `healthcheck { test { ... }; interval = "1m"; startPeriod =
"30s"; startInterval = "1s" }`. Refresh compares the healthcheck with the
live container (durations as durations, so `"1m"` is Docker's `"1m0s"`); a
different check, for example on an imported container, replaces it.

`healthcheck { disable = true }` turns off a healthcheck the image defines
(Docker's test `NONE`); `wait` then waits only for the container to run.

Refresh also checks `volumes` (bind strings, relative host paths resolved as
on create), `secrets` (each file bound read-only at its target) and
`logging` (the driver and the configured options) against the live
container.

### Configuration

By default the provider talks to the daemon the `DOCKER_HOST`, `DOCKER_CERT_PATH`, `DOCKER_TLS_VERIFY` and `DOCKER_API_VERSION` environment variables name, else the local one. Settings in the `docker` block take precedence:

```pkl
docker {
  host = "tcp://build-host:2376"   // or "unix:///var/run/docker.sock"
  certPath = "/etc/picklr/docker-tls"  // ca.pem, cert.pem and key.pem for a TLS daemon
  apiVersion = "1.45"              // otherwise negotiated with the daemon
}
```

The settings are saved in state, so `destroy` and `refresh` reach the same daemon whatever the environment says.

Images and containers pull from private registries with `registryAuth`, keyed by registry host (`docker.io` for images without one):

```pkl
docker {
  registryAuth {
    ["ghcr.io"] { username = "me"; password = read("env:GHCR_TOKEN") }
  }
}
```

Like the other settings, the credentials are saved in state, so encrypt state (see [State encryption](state-management.md#state-encryption)) when it holds a password; `plan`, `show` and `state` output mask it.

To manage resources on more than one daemon, add aliases and pick one per resource with `providerAlias`, as with [AWS](#more-than-one-region-or-account); settings an alias leaves unset come from the `docker` block:

```pkl
docker {
  providerAliases {
    ["build"] { host = "tcp://build-host:2376"; certPath = "/etc/picklr/build-tls" }
  }
  volumes {
    ["cache"] { providerAlias = "build" }
  }
}
```

### Images

A `docker_image` pulls its name from a registry, or builds it when `buildContext` is set:

```pkl
docker {
  images {
    ["my-app:latest"] {
      buildContext = "./app"           // honours ./app/.dockerignore
      dockerfile = "Dockerfile"
      buildArgs { ["VERSION"] = "1.4" }
      labels { ["org.example.team"] = "web" }
      target = "runtime"               // a stage of a multi-stage Dockerfile
      platform = "linux/amd64"         // also used for pulls
    }
  }
}
```

State records a hash of the build context's files (those `.dockerignore` keeps, by path, mode and content, not times), so when they change the next plan replaces the image with a rebuild: `~ buildContext = "./app" # contents changed, forces replacement`. A failing Dockerfile step fails the apply with the daemon's error and the last lines of build output.

Destroying (or replacing) an image removes it from the daemon. Set `keepLocally = true` to leave it there, for containers or tools outside Picklr; switching the setting is an in-place update. The key of an `images` entry is the image's name and tag. [`examples/docker-image`](../examples/docker-image) builds one.


`tags` adds more tags to the image after it is built or pulled, e.g.
`tags { "my-app:latest" }`. Changing the list updates the image in place:
new tags are added and dropped ones untagged. Destroy removes them with the
image unless `keepLocally` is set. Refresh reports a tag removed, or moved to
another image, outside Picklr as drift, and the next apply tags the image
again in place.

`push = true` pushes the image and its tags to their registry after the
build, with the `registryAuth` credentials for that registry, and records the
pushed digest in state as `repo_digest` (`name@sha256:...`), so a container
can be pinned with `ptr://docker_image/<name>/repo_digest`. Turning `push` on,
or adding tags, pushes in place without rebuilding. Destroy doesn't delete
anything from the registry.

Builds also take `noCache` (skip the build cache), `pull` (pull newer base
images), `cacheFrom` (images to use as cache sources), `network` (for `RUN`
instructions, e.g. `"host"`), `extraHosts` (hostname to address, in
`/etc/hosts` during the build) and `shmSize` (`/dev/shm` during the build).
They decide how the next build runs, so changing them updates the resource
in place without rebuilding. `force = true` builds with `noCache` and `pull`
together; turning it on rebuilds the image.

A pulled image (no `buildContext`) records the registry digest it was
pulled at as `repo_digest`, so a container can be pinned to exactly that
image with `ptr://docker_image/<name>/repo_digest`. With
`keepUpdated = true`, every plan asks the registry (with `registryAuth`)
which digest the tag names now, and a tag that has moved plans a
replacement that pulls it again:
`~ name = "postgres:17" # contents changed, forces replacement`. If the
registry can't be reached, the plan logs a warning and treats the image as
unchanged. Switching `keepUpdated` is an in-place update.

### Image tags

`tags`, keyed by the new name, gives an existing image another name, like
`docker tag`. `sourceImage` is the image's name or ID. A tag of an image
declared in the same block's `images` is created after it and set again
whenever that image is rebuilt or pulled again; a source that now names
another image for any other reason is tagged again at the next apply, and so
is a tag removed or moved outside Picklr (with `--refresh`). Destroying a
tag removes only that name.

```pkl
docker {
  images {
    ["myapp:1.4"] { buildContext = "./app" }
  }
  tags {
    ["myapp:latest"] { sourceImage = "myapp:1.4" }
  }
}
```

### Run-once containers

`attach = true` runs a container once, like a migration or seed job: apply
waits for it to exit (within `waitTimeout`, default 60s), and fails, with
the exit code and last lines of output, when the code isn't 0 (the
container is removed). Dependents are created only after it has exited, and
state records `exit_code`; with `logs = true` also `container_logs` (the
last 64 KiB of output), which other resources can reference. An exited
run-once container isn't drift. Any change replaces it, so it runs again;
add a trigger to rerun it on demand. `attach` can't be combined with
`wait`, a restart policy or `postStart` hooks.

```pkl
["migrate"] {
  image = "myapp:1.4"
  command { "./manage"; "migrate" }
  attach = true
  waitTimeout = 10.min
  networks { "backend" }
}
```

### Uploads

`uploads` on a `docker_container` copies files into it after it is created
and before it starts, so a configuration file or script needs no bind mount
of a host path. Give each file's `path` and one of `content`,
`contentBase64` (binary files) or `source` (a host file; `./` and `../`
paths are relative to the directory Picklr runs in), and optionally `mode`
(default `0o644`). Missing directories are created. A change to an upload
replaces the container; with `source`, add a trigger on the file's hash, or
use `content = read("file").text`, so a change to the file does too:

```pkl
["api"] {
  image = "myapp:1.4"
  uploads {
    new { path = "/etc/api/api.conf"; content = read("api.conf").text }
    new { path = "/usr/local/bin/entry.sh"; source = "./entry.sh"; mode = 0o755 }
  }
}
```

### Triggers

`triggers` on a `docker_image` or `docker_container` is a map of strings
that Docker never sees: any change to it replaces the resource. Use it for
what Picklr can't otherwise see change, such as a configuration file a
container reads from a bind mount, or files an image's Dockerfile copies
from outside its build context:

```pkl
["api"] {
  image = "myapp:1.4"
  mounts { new { type = "bind"; source = "./api.conf"; target = "/etc/api.conf"; readOnly = true } }
  triggers { ["config"] = read("api.conf").text.sha256 }
}
```

### Networks

`ipam` sets a network's address ranges, so it doesn't clash with a VPN or
another network the daemon would otherwise pick a range next to. Each range
takes a `subnet` and optionally a `gateway` and an `ipRange` (the part of the
subnet containers get addresses from); a gateway or range outside its subnet
fails the apply. `enableIpv6 = true` turns on IPv6 (give an IPv6 subnet unless
the daemon has default IPv6 pools).

```pkl
docker {
  networks {
    ["backend"] {
      ipam {
        new { subnet = "172.28.0.0/16"; gateway = "172.28.0.1"; ipRange = "172.28.5.0/24" }
      }
    }
  }
}
```

Refresh compares the configured ranges with the live network: a missing
subnet, or a different gateway or range where one is configured, is drift and
the next plan replaces the network. A gateway the daemon picked isn't.

`attachable = true` lets containers Picklr doesn't manage attach to the
network, and `options` passes driver options, such as
`["com.docker.network.driver.mtu"] = "1400"` for a bridge inside a VPN with a
smaller MTU. Changing either replaces the network; refresh compares them with
the live network (options the daemon adds aren't drift).

### Published ports

`ports` maps a host port to a container port over TCP on every interface.
`publish` adds a protocol (`tcp`, `udp` or `sctp`), a host address, and a host
port the daemon picks when `hostPort` is left out:

```pkl
docker {
  containers {
    ["dns"] {
      image = "coredns/coredns"
      publish {
        new { containerPort = 53; protocol = "udp"; hostIp = "127.0.0.1"; hostPort = 5353 }
        new { containerPort = 8080 } // a free host port
      }
    }
  }
}
```

State records the host port each published port was bound to as
`published_ports["<containerPort>/<protocol>"]`, so another resource can use
`ptr://docker_container/dns/published_ports["8080/tcp"]`. Refresh treats a
missing binding, or one on another host address or port, as drift.

### Container networks and volume options

A container joins every network in `networks` (the first is its network mode;
the rest are connected before it starts). `networkAliases` gives it extra DNS
names on each of them:

```pkl
docker {
  containers {
    ["api"] {
      image = "my-api:1"
      networks { "frontend"; "backend" }
      networkAliases { "api"; "api.internal" }
    }
  }
  volumes {
    ["shared"] {
      driverOpts { ["type"] = "nfs"; ["o"] = "addr=10.0.0.5,rw"; ["device"] = ":/exports/shared" }
      labels { ["team"] = "platform" }
    }
  }
}
```

Volumes take `driverOpts` (e.g. an NFS or tmpfs mount for the local driver)
and `labels`. Refresh treats a network the container left, a missing alias,
or a changed volume option or label as drift. Attributes that hold a
`ptr://` reference aren't compared, since state records the reference rather
than the value it resolved to.

### Network mode and fixed addresses

Instead of joining networks, a container can use the host's network stack
(`networkMode = "host"`), have no networking (`"none"`), use the default
bridge (`"bridge"`), or share another container's network stack
(`"container:<name>"`, e.g. a sidecar that reaches the main container on
localhost). `networkMode` can't be combined with `networks`, and only
`"bridge"` can publish ports.

On a network with a subnet (`ipam`), `ipv4Address` gives the container a
fixed address on its first network, and `macAddress` a fixed MAC address:

```pkl
docker {
  networks {
    ["backend"] { ipam { new { subnet = "10.5.0.0/24" } } }
  }
  containers {
    ["db"] {
      image = "postgres:16"
      networks { "ptr://docker_network/backend/name" }
      ipv4Address = "10.5.0.10"
    }
    ["db-exporter"] {
      image = "prometheuscommunity/postgres-exporter"
      networkMode = "container:db"
      dependsOn { "docker_container.db" }
    }
  }
}
```

Changing any of these replaces the container. Refresh treats a different
mode, or an address the container no longer has on any network, as drift; a
container sharing the stack of one that has since been replaced is drift too.

### Entrypoint, hostname and DNS

`entrypoint` replaces the image's entrypoint (`command` then becomes its
arguments). `hostname` sets the container's hostname and `domainname` its
domain name, `dns`, `dnsSearch` and `dnsOptions`
its resolvers, search domains and `resolv.conf` options (e.g. `"ndots:2"`),
and `extraHosts` adds `/etc/hosts` entries
(an address, or `"host-gateway"` for the host):

```pkl
docker {
  containers {
    ["worker"] {
      image = "alpine:3.20"
      entrypoint { "/bin/sh"; "-c" }
      command { "exec ./worker" }
      hostname = "worker-1"
      dns { "1.1.1.1" }
      dnsSearch { "corp.internal" }
      extraHosts { ["db.internal"] = "10.20.30.40" }
    }
  }
}
```

Refresh treats a different entrypoint, hostname, domain name or DNS server, a
missing search domain or DNS option, or a changed extra host as drift.

`tmpfs` mounts in-memory filesystems by container path, each with its mount
options (`""` for none), and `utsMode = "host"` shares the host's hostname
and domain name (so `hostname` can't be set with it):

```pkl
["cache"] {
  image = "alpine:3.20"
  tmpfs { ["/run"] = "size=64m,mode=1777"; ["/tmp"] = "" }
}
```

A changed `tmpfs` or `utsMode`, here or live, replaces the container.

`links` adds legacy links, alias to container name: on the default bridge
network the linked container's address goes in `/etc/hosts` under the alias
(on other networks the alias works like a network alias). Reference the
container with `ptr://` so it is created first. `cgroupnsMode` is
`"private"` or `"host"` (the daemon's default otherwise), and
`deviceCgroupRules` allows device access, e.g. `"c 1:3 mr"`:

```pkl
["app"] {
  image = "alpine:3.20"
  links { ["database"] = "ptr://docker_container/db/name" }
  cgroupnsMode = "private"
  deviceCgroupRules { "c 1:3 mr" }
}
```

A changed link, cgroup namespace or missing device rule, here or live,
replaces the container.

### Annotations and lifecycle hooks

`annotations` attaches OCI annotations, which the daemon passes to the
runtime. `postStart` hooks run in the container with exec, in order, once it
has started (and passed `wait`/`mustRun`); one that exits non-zero fails the
apply, with its exit code and last lines of output, and the container is
removed. `preStop` hooks run before the container is stopped and removed,
on destroy or replacement; their failures are logged and the container is
removed anyway. A hook takes `command`, and optionally `user`, `workingDir`,
`environment` and `privileged`:

```pkl
["app"] {
  image = "myapp:1.4"
  annotations { ["com.example.team"] = "core" }
  postStart {
    new { command { "./migrate"; "--wait" }; environment { ["MODE"] = "online" } }
  }
  preStop {
    new { command { "sh"; "-c"; "./drain && sleep 5" } }
  }
}
```

Changing hooks updates the resource in place (postStart runs only when a
container starts; preStop is kept in state for the delete). A changed
annotation, here or live, replaces the container.

### Platform

`platform = "linux/arm64"` (os/arch, optionally with a variant such as
`linux/arm/v7`) creates the container for that platform, pulling that variant
of a multi-platform image when the local image is for another one. Running an
architecture other than the host's needs emulation (QEMU/binfmt) on the
Docker host. Refresh reads the platform from the container's image (a
platform without a variant matches any variant), and changing it replaces the
container.

### Pull policy

Like `docker run`, a container's image is pulled only when it isn't present
(`pullPolicy = "missing"`, the default). `"always"` pulls before every
create, so a tag that moved in the registry is picked up the next time the
container is created; `"never"` fails the apply when the image isn't
present, e.g. for images loaded or built outside Picklr. Changing the policy
updates the resource in place without touching the container. To rebuild or
re-pull on a schedule, manage the image with a `docker_image`.

### Container mounts

`mounts` is the checked alternative to `volumes` strings: each entry has a
`type` (`bind`, `volume` or `tmpfs`), a `target` inside the container, a
`source` (a host path, with `./` and `../` resolved against the
configuration's directory, or a volume name; none for tmpfs), `readOnly`, and
for tmpfs a `tmpfsSize`:

```pkl
docker {
  containers {
    ["app"] {
      image = "my-app:1"
      mounts {
        new { type = "bind"; source = "./config"; target = "/etc/app"; readOnly = true }
        new { type = "volume"; source = "app-data"; target = "/var/lib/app" }
        new { type = "tmpfs"; target = "/tmp"; tmpfsSize = 64.mib }
      }
    }
  }
}
```

Refresh treats a missing mount, or one with another source, read-only flag
or size, as drift.

### More resource limits

Besides `memory` and `cpus`, `memoryReservation` (a soft limit the kernel
reclaims down to under memory pressure), `memorySwap` (memory plus swap, or
`"unlimited"`; twice `memory` by default), `pidsLimit`, `cpuShares` (CPU
weight when CPUs are contended; Docker's default is 1024) and `cpusetCpus`
(the CPUs it may run on, e.g. `"0-2"`), `cpuPeriod` and `cpuQuota` (CFS
scheduling in microseconds: a quota of half the period is half a CPU; an
alternative to `cpus`, which can't be combined with them) and `blkioWeight`
(block IO weight from 10 to 1000; Docker discards it, with a warning, where
the kernel lacks IO weights, and refresh then doesn't report it) change in place,
without recreating the container. Removing one replaces the container, since
Docker can't lift a limit from a running one. Refresh treats a limit changed
outside Picklr as drift, and apply restores it in place.

Per-device block IO settings take a device path of the Docker host:
`blkioWeightDevice` (weights from 10 to 1000), `blkioDeviceReadBps` and
`blkioDeviceWriteBps` (data sizes per second) and `blkioDeviceReadIops` and
`blkioDeviceWriteIops` (operations per second). Docker sets them only when
it creates a container, so changing one replaces it. Like the OOM settings,
Docker drops limits the kernel can't apply, and refresh then doesn't report
them:

```pkl
["batch"] {
  image = "alpine:3.20"
  blkioDeviceReadBps { ["/dev/sda"] = 20.mib }
  blkioDeviceWriteIops { ["/dev/sda"] = 500 }
}
```

### GPUs

`gpus` requests devices from a device driver, like `docker run --gpus`:
`new { count = "all" }` for every GPU, a `count`, or specific `deviceIds`,
with an optional `driver` (e.g. `"nvidia"`), `capabilities` (`"gpu"` by
default; a device must have them all) and driver `options`. The Docker host
needs the vendor's container toolkit; without it the container can't start
and the apply fails with Docker's error. Changing a request replaces the
container.

```pkl
["trainer"] {
  image = "nvidia/cuda:12.6.0-base-ubuntu24.04"
  gpus { new { driver = "nvidia"; deviceIds { "0"; "1" }; capabilities { "gpu"; "compute" } } }
}
```

### Terminal, stdin and groups

`tty = true` allocates a pseudo-terminal and `stdinOpen = true` keeps stdin
open, for processes that need them (an interactive shell kept running, a
REPL). `groupAdd` adds groups, by name or ID, to the container's user, e.g.
for access to a device or a shared volume owned by a group. Changing any of
them replaces the container; refresh compares them with the live container.

### Out-of-memory behaviour

`oomScoreAdj` (from -1000, never, to 1000) makes the kernel's OOM killer more
or less likely to pick the container's processes, `oomKillDisable = true`
keeps it from killing them when the container hits its `memory` limit (set
one, or the host itself can run out), and `memorySwappiness` (0 to 100) sets
how readily the container's memory is swapped out. On cgroup v2 hosts Docker
discards `oomKillDisable` and `memorySwappiness` (with a warning), and
refresh then doesn't report them. Changing any of them replaces the
container; refresh compares them with the live container.

### Namespaces, cgroup parent and runtime

`pidMode = "host"` shares the host's PID namespace, and
`pidMode = "container:<name>"` another container's, e.g. for a debugging
sidecar that sees the main process. `ipcMode` is `"private"`, `"shareable"`
(so other containers may join it), `"none"`, `"host"` or
`"container:<name>"` (a container whose IPC namespace is shareable).
`usernsMode = "host"` turns off user namespace remapping for the container
when the daemon has it on. `cgroupParent` puts the container's cgroup under
another one, and `runtime` picks the OCI runtime, e.g. `"runsc"` for gVisor
(the daemon's default, usually `"runc"`, otherwise):

```pkl
docker {
  containers {
    ["app"] {
      image = "myapp:1.4"
      ipcMode = "shareable"
    }
    ["debug"] {
      image = "alpine:3.20"
      command { "sleep"; "infinity" }
      pidMode = "container:app"
      ipcMode = "container:app"
      dependsOn { "docker_container.app" }
    }
  }
}
```

A container sharing another's namespace needs it to exist first, so give it
`dependsOn`. Changing any of these settings replaces the container; refresh
compares them with the live container, reading a shared container recorded by
ID back as its name.

### Volumes from other containers

`volumesFrom` mounts every volume of other containers at the same paths, each
optionally with `:ro` or `:rw` (the source's mode by default):

```pkl
docker {
  containers {
    ["backup"] {
      image = "alpine:3.20"
      command { "sleep"; "infinity" }
      volumesFrom { "db:ro" }
      dependsOn { "docker_container.db" }
    }
  }
}
```

The source container must exist first, so give it `dependsOn`. Docker can't
share a source's `tmpfs` mounts this way, and refuses to create the container.
Changing the list replaces the container; refresh compares it with the live
container.

### Ulimits and shared memory

`ulimits` sets resource limits by name (`hard` defaults to `soft`), and
`shmSize` the size of `/dev/shm` (Docker's default is 64 MiB):

```pkl
docker {
  containers {
    ["db"] {
      image = "postgres:17"
      ulimits { ["nofile"] { soft = 65536 } }
      shmSize = 256.mib
    }
  }
}
```

Refresh treats a changed or missing limit, or another shared memory size, as
drift.

### Devices and sysctls

`devices` gives the container host devices (`containerPath` defaults to the
host path; `permissions` is some of `r`, `w` and `m`, all by default), and
`sysctls` sets namespaced kernel parameters:

```pkl
docker {
  containers {
    ["mounter"] {
      image = "my-fuse-tool:1"
      devices { new { hostPath = "/dev/fuse" } }
      capAdd { "SYS_ADMIN" }
      sysctls { ["net.core.somaxconn"] = "1024" }
    }
  }
}
```

Refresh treats a missing device or a changed sysctl as drift.

### Stopping and init

`stopSignal` sets the signal Docker sends on stop (for example `"SIGQUIT"` for
a graceful nginx shutdown), `stopTimeout` how long it waits for the container
to exit before killing it (whole seconds), and `init = true` runs an init
process (tini) as PID 1, which forwards signals and reaps zombie processes:

```pkl
docker {
  containers {
    ["worker"] {
      image = "myorg/worker:1"
      stopSignal = "SIGINT"
      stopTimeout = 30.s
      init = true
    }
  }
}
```

Changing any of them replaces the container. Refresh compares them with the
live container (`"SIGINT"` and `"INT"` are the same signal; an unset timeout
is Docker's 10 seconds).

### Container security

`capDrop` and `capAdd` take Linux capability names (with or without the
`CAP_` prefix, any case; `"ALL"` for every one), `privileged = true` gives the
container every capability and the host's devices, `readOnly = true` mounts
its root filesystem read-only, and `securityOpt` passes options such as
`"no-new-privileges"`:

```pkl
docker {
  containers {
    ["web"] {
      image = "nginx:1.27"
      capDrop { "ALL" }
      capAdd { "NET_BIND_SERVICE"; "CHOWN"; "SETUID"; "SETGID" }
      readOnly = true
      securityOpt { "no-new-privileges" }
    }
  }
}
```

Changing any of them replaces the container. Refresh treats a different
capability set, privileged or read-only flag, or a missing security option
as drift.

[`examples/docker-hardened`](../examples/docker-hardened) puts these settings
together: a web server and a cache on networks with fixed subnets, the web
server published on 127.0.0.1 only with a read-only root filesystem, dropped
capabilities, tmpfs mounts, limits and a health check it waits for.

### Docker data sources

`picklr:/docker/Data.pkl` looks up objects that already exist:

| Class | Setting | Attributes |
|-------|---------|------------|
| `Image` | `image` (name or ID) | `id`, `repo_tags`, `repo_digests`, `created` |
| `Network` | `network` (name or ID) | `id`, `driver`, `internal`, `subnets`, `gateways`, `labels` |
| `Volume` | `volume` | `name`, `driver`, `mountpoint`, `labels` |
| `Container` | `container` (name or ID) | `id`, `name`, `image`, `image_id`, `running`, `status`, `ip_addresses` (network to IPv4 address), `published_ports` (`"80/tcp"` to host port), `labels` |
| `RegistryImage` | `image` (name and tag, read from the registry without pulling, with `registryAuth`) | `digest`, `name_with_digest` (`<repository>@<digest>`), `platforms` |

```pkl
import "picklr:/docker/Data.pkl"

local shared = new Data.Network { name = "shared"; network = "platform-net" }
data { shared }
// shared.output("subnets[0]"), shared.output("id")
```

Pin a container to the digest a tag names now, so a later push to the tag
replaces it at the next apply rather than whenever the image is next pulled:

```pkl
local nginx = new Data.RegistryImage { name = "nginx"; image = "nginx:1.27" }
data { nginx }
docker {
  containers {
    ["web"] { image = nginx.output("name_with_digest") }
  }
}
```

## Local Provider

The local provider manages files on, and runs commands on, the machine
Picklr runs on. Its resources go in `resources`; it needs no settings.

### local_file

`picklr:/local/File.pkl` writes a file: `path` (relative to the directory
Picklr runs in; missing directories are created), `content`,
`contentBase64` or `source` (a file to copy, relative to the same directory),
`mode` (default `0o644`) and `directoryMode` (default `0o755`, for the
missing directories it creates; existing ones are left alone). Every plan compares a copied file with its
source, so editing the source updates the copy in place (the plan marks
`source` "contents changed"). Content and mode change in
place; a new path replaces the file. Destroy removes it. With `--refresh`, a
file deleted or edited outside Picklr is written again. State records the
file's `sha256` and `size`, and the content hashes `content_md5`,
`content_sha1`, `content_sha256`, `content_sha512`, `content_base64sha256`
and `content_base64sha512` (reference them like any attribute, e.g. as a
trigger); add `sensitiveProperties { "content" }` to mask the content in
plans.

```pkl
import "picklr:/local/File.pkl"

resources {
  new File.File {
    name = "kubeconfig"
    path = "out/kubeconfig"
    content = "..."
    mode = 0o600
  }
}
```

### local_sensitive_file

`File.pkl`'s `SensitiveFile` is a `local_file` for secrets: `content` and
`contentBase64` are masked in plans, state output and drift, and `mode`
defaults to `0o600`. It writes, detects drift and deletes like `File`.

```pkl
resources {
  new Tls.PrivateKey { name = "deploy"; algorithm = "ED25519" }
  new File.SensitiveFile {
    name = "deploy-key"
    path = "keys/deploy.pem"
    content = "ptr://tls_private_key/deploy/private_key_pem"
  }
}
```

### local_command

`picklr:/local/Command.pkl` runs `command` (a program and its arguments; no
shell, so write `"sh"; "-c"; "..."` for one) when the resource is created,
with extra `environment` variables and an optional `workingDir`, stopping it
after `runTimeout` (default 10 minutes). A non-zero exit fails the apply
with the last lines of stderr; a failed command is never retried. State
records `exit_code` and `stdout` (trimmed, the last 64 KiB), which other
resources can reference. `destroyCommand` runs on destroy and before a
replacement; changing it is an in-place update. Any other change, including
`triggers`, replaces the resource and runs the command again.

```pkl
import "picklr:/local/Command.pkl"

resources {
  new Command.Command {
    name = "migrate"
    command { "./scripts/migrate.sh" }
    environment { ["DATABASE_URL"] = "ptr://aws:RDS.Instance/db/endpoint" }
    triggers { ["schema"] = read("schema.sql").text.sha256 }
  }
}
```

### Local file data source

`picklr:/local/Data.pkl`'s `File` reads a file while planning: attributes
`content` (empty unless the file is UTF-8 text), `content_base64`, `sha256`,
`size` and the same content hashes as `local_file`. Unlike Pkl's own `read()`, the value is recorded with the plan
and in state, and a missing file fails the plan with its path.

```pkl
import "picklr:/local/Data.pkl"

local schema = new Data.File { name = "schema"; path = "schema.sql" }
data { schema }
// schema.output("sha256"), e.g. as a trigger
```

`decode = "json"` or `"yaml"` also parses the file into `decoded` (the same
decoder as `http_data`), so settings kept in a file can feed resources by
path, e.g. `settings.output("decoded.app.greeting")`.

## Random Provider

The random provider generates values once, when the resource is created,
and keeps them in state, so they stay the same on every plan. Any change to
a resource's settings, or to its `triggers` (a string map of values it
depends on), replaces it with a new value. Its resources go in `resources`;
it needs no settings. Values come from the operating system's secure random
source.

### random_string

`picklr:/random/Random.pkl`'s `RandomString` generates `length` characters
from the enabled classes: `lower`, `upper`, `numeric` and `special` (all on
by default; `overrideSpecial` replaces the default special characters
`!@#$%&*()-_=+[]{}<>:?`), with at least `minLower`, `minUpper`,
`minNumeric` and `minSpecial` of each. Reference it as
`ptr://random_string/<name>/result`.

```pkl
import "picklr:/random/Random.pkl"

resources {
  new Random.RandomString {
    name = "suffix"
    length = 8
    upper = false
    special = false
  }
}
```

### random_password

`RandomPassword` takes the same settings with password defaults: 16
characters and at least one of each enabled class. Its `result` is
sensitive (`sensitiveProperties { "result" }`), so plans, `state show` and
`show` mask it; `picklr output` still prints an output that references it
(mark that output sensitive with `sensitiveOutputs` too).

```pkl
resources {
  new Random.RandomPassword { name = "db" }
  new RDS.Instance {
    name = "db"
    // ...
    masterUserPassword = "ptr://random_password/db/result"
  }
}
```

### random_id and random_integer

`RandomId` generates `byteLength` random bytes (default 8) for unique names.
Its attributes are the bytes as `hex`, `b64_url` (URL-safe base64 without
padding), `b64_std` (standard base64) and `dec` (an unsigned decimal
number), each starting with the optional `prefix`. `RandomInteger`
generates a whole number from `min` to `max`, inclusive, as `result`.
`examples/random-values` uses both.

```pkl
resources {
  new Random.RandomId {
    name = "bucket"
    byteLength = 4
    prefix = "logs-"
  }
  new S3.Bucket {
    name = "logs"
    bucket = "ptr://random_id/bucket/hex"
  }
}
```

### random_bytes

`RandomBytes` generates `length` (default 32) secret random bytes, as
`base64` (standard, padded) and `hex`, for keys and other secrets that are
raw bytes. Both attributes are sensitive, so plans and `state show` mask
them; mark outputs that reference them in `sensitiveOutputs` too.

```pkl
resources {
  new Random.RandomBytes { name = "signing-key"; length = 64 }
}
outputs { ["signing_key"] = "ptr://random_bytes/signing-key/base64" }
sensitiveOutputs { "signing_key" }
```

### random_pet

`RandomPet` generates a readable name as `result`: `length` words (default
2) joined by `separator` (default `-`), an animal after one adjective, or
after an adverb and adjectives for three or more, with an optional
`prefix` word first, e.g. `dev-boldly-quiet-otter`.

```pkl
resources {
  new Random.RandomPet { name = "cluster"; prefix = "dev" }
}
```

### random_uuid and random_shuffle

`RandomUuid` generates a version 4 UUID as `result`. `RandomShuffle`
records `input` in a random order as the list `result`, keeping only the
first `resultCount` values when that is set; reference one value with an
index, such as `result[0]`.

```pkl
resources {
  new Random.RandomShuffle {
    name = "zones"
    input { "us-east-1a"; "us-east-1b"; "us-east-1c" }
    resultCount = 2
  }
  new EC2.Subnet {
    name = "a"
    vpcId = "ptr://aws:EC2.Vpc/main/id"
    cidrBlock = "10.0.1.0/24"
    availabilityZone = "ptr://random_shuffle/zones/result[0]"
  }
}
```

## Time Provider

The time provider records timestamps in state. Its resources go in
`resources`; it needs no settings. Any change to a resource's settings, or
to its `triggers`, replaces it.

### time_static

`picklr:/time/Time.pkl`'s `Static` records the time it was created, or a
fixed `rfc3339` time, and keeps it until it is replaced. Attributes:
`rfc3339` (UTC), `unix`, `year`, `month`, `day`, `hour`, `minute` and
`second`.

```pkl
import "picklr:/time/Time.pkl"

resources {
  new Time.Static { name = "created" }
  new S3.Bucket {
    name = "logs"
    tags { ["CreatedAt"] = "ptr://time_static/created/rfc3339" }
  }
}
```

### time_rotating

`Rotating` records a time like `Static` and when it rotates, as
`rotation_rfc3339`: `rotationDays`, `rotationHours` and `rotationMinutes`
added together after the recorded time, or a fixed `rotationRfc3339`. The
first plan after that time replaces it, even though its configuration
hasn't changed. Changing the rotation settings moves the rotation time in
place. Name it in another resource's `lifecycle.replaceTriggeredBy` to
rotate that resource on a schedule:

```pkl
resources {
  new Time.Rotating { name = "quarterly"; rotationDays = 90 }
  new Random.RandomPassword {
    name = "db"
    lifecycle { replaceTriggeredBy { "time_rotating.quarterly" } }
  }
}
```

Rotation happens when Picklr plans, so run plans on a schedule (e.g. in CI)
for it to happen on time.

### time_offset

`Offset` records a time offset from a base: the time of creation, or
`baseRfc3339`. `offsetYears`, `offsetMonths`, `offsetDays`, `offsetHours`,
`offsetMinutes` and `offsetSeconds` are added together (negative values go
back; months and years follow the calendar). Attributes: those of `Static`
for the offset time, and `base_rfc3339`. New offsets update it in place,
computed from the recorded base; `triggers` or a new base replace it.

```pkl
resources {
  new Time.Offset { name = "cert-expiry"; offsetYears = 1 }
}
```

### time_sleep

`Sleep` waits `createDuration` when it is created and `destroyDuration`
before it is destroyed, for APIs that need time between dependent changes.
Resources that depend on it are created after the wait, and what it depends
on is destroyed after the destroy wait. Changing the durations updates it in
place without waiting. A wait cut short (by a second interrupt or the
resource's apply `timeout`) fails without a retry.

```pkl
resources {
  new IAM.Role { name = "app" /* ... */ }
  new Time.Sleep {
    name = "role-propagation"
    createDuration = 10.s
    dependsOn { "aws:IAM.Role.app" }
  }
  new Lambda.Function {
    name = "app"
    // ...
    dependsOn { "time_sleep.role-propagation" }
  }
}
```

## TLS Provider

The tls provider generates private keys and certificates with Go's crypto
packages and keeps them in state, so encrypt state (or keep it in a private
backend) when you use it. Its resources go in `resources`; it needs no
settings. Any change to a resource's settings, or to its `triggers`,
replaces it.

### tls_private_key

`picklr:/tls/Tls.pkl`'s `PrivateKey` generates an `algorithm` `"RSA"`
(`rsaBits`, default 2048), `"ECDSA"` (`ecdsaCurve` `"P224"`, `"P256"`,
`"P384"` or `"P521"`) or `"ED25519"` key. Attributes: `private_key_pem`
(PKCS#1 for RSA, SEC 1 for ECDSA, PKCS#8 for ED25519) and
`private_key_pem_pkcs8`, both sensitive; `public_key_pem`;
`public_key_openssh` with `public_key_fingerprint_md5` and
`public_key_fingerprint_sha256` as `ssh-keygen -l` prints them (empty for
P-224, which SSH doesn't support).

```pkl
import "picklr:/tls/Tls.pkl"

resources {
  new Tls.PrivateKey { name = "deploy"; algorithm = "ED25519" }
  new EC2.KeyPair {
    name = "deploy"
    publicKey = "ptr://tls_private_key/deploy/public_key_openssh"
  }
}
```

### tls_public_key_data

`Tls.PublicKey` is a data source for the public half of a private key made
outside Picklr: give it `privateKeyPem` (PKCS#1, SEC 1 or PKCS#8) and read
`algorithm`, `public_key_pem`, `public_key_openssh`,
`public_key_fingerprint_md5` and `public_key_fingerprint_sha256`, the same
encodings `tls_private_key` records. The private key is never recorded.

```pkl
local deployKey = new Tls.PublicKey { name = "deploy"; privateKeyPem = read("keys/deploy.pem").text }
data { deployKey }
outputs { ["deploy_ssh"] = deployKey.output("public_key_openssh") }
```

### tls_certificate_data

`Tls.CertificateInfo` is a data source for the PEM certificates in
`content` (a chain or CA bundle; other PEM blocks are skipped). Its
`certificates` attribute lists each one in order with `subject`, `issuer`,
`serial_number`, `not_before` and `not_after` (RFC 3339, UTC), `is_ca`,
`dns_names`, `ip_addresses`, `signature_algorithm`,
`public_key_algorithm`, `sha1_fingerprint`, `sha256_fingerprint`
(lowercase hex of the DER) and `cert_pem`. Nothing is fetched over the
network.

```pkl
local chain = new Tls.CertificateInfo { name = "chain"; content = read("certs/chain.pem").text }
data { chain }
outputs { ["leaf_expires"] = chain.output("certificates[0].not_after") }
```

### tls_self_signed_cert

`SelfSignedCert` signs a certificate with `privateKeyPem` (usually a
reference to a `PrivateKey`'s `private_key_pem`; masked in plans) for a
`subject` (`commonName`, `organization`, `organizationalUnit`, `country`,
`province`, `locality`, `streetAddress`, `postalCode`, `serialNumber`),
`dnsNames`, `ipAddresses` and `uris`. It is valid for `validityPeriodHours`
from when it is created, for the `allowedUses` (key usages such as
`digital_signature`, `key_encipherment` and `cert_signing`, and extended key
usages such as `server_auth` and `client_auth`; the default suits a TLS
server); `isCaCertificate` makes it a certificate authority. Attributes:
`cert_pem`, `validity_start_time` and `validity_end_time`. With
`earlyRenewalHours`, the first plan within that many hours of expiry (or
after it) replaces it.

```pkl
resources {
  new Tls.PrivateKey { name = "dev"; algorithm = "ECDSA" }
  new Tls.SelfSignedCert {
    name = "dev"
    privateKeyPem = "ptr://tls_private_key/dev/private_key_pem"
    subject { commonName = "localhost" }
    dnsNames { "localhost" }
    validityPeriodHours = 720
    earlyRenewalHours = 168
  }
}
```

### tls_cert_request and tls_locally_signed_cert

`CertRequest` makes a certificate signing request (`cert_request_pem`) from
`privateKeyPem`, a `subject`, `dnsNames`, `ipAddresses` and `uris`, for a
`LocallySignedCert` or an outside certificate authority. `LocallySignedCert`
signs `certRequestPem` with a certificate authority's `caPrivateKeyPem` and
`caCertPem` (which must be a CA certificate, e.g. a `SelfSignedCert` with
`isCaCertificate`), taking the subject and names from the request and the
validity, uses and early renewal settings of a self-signed certificate.
`examples/tls-local-ca` builds a development CA and a server certificate.

## Archive Provider

The archive provider builds zip and `.tar.gz` files on the machine Picklr
runs on, most often a Lambda function's code. It needs no settings.

### archive_file

`picklr:/archive/Archive.pkl`'s `File` writes a zip to `outputPath` from
inline `sources` (archive path to text), `files` (archive path to a file
path; executable files keep their executable bit) and a `sourceDir` (files
added under their paths relative to it, minus `excludes` glob patterns; a
pattern without a slash also matches any file or directory of that name,
such as `node_modules`). Entries are written in name order with a fixed
timestamp, so the same files always give the same bytes. Attributes:
`output_path`, `output_sha256`, `output_base64sha256`, `output_md5`,
`output_size`, `sources_hash` and `entries`.

`type = "tar.gz"` writes a gzipped tar instead of a zip, just as
deterministically: entries in name order with fixed timestamps, no owner
names or IDs, and no gzip file name or time. Changing `type` replaces the
archive.

Every plan reads the sources again: when they hash differently from what
state records, the archive is replaced, and the plan marks the source
attributes as forcing it. A changed setting or `triggers` entry replaces it
too, and an archive deleted or edited outside Picklr is written again after
a refresh. Destroy removes the file.

A Lambda function or layer built from it references the path as `code` and
the checksum as `codeSha256`, so editing a source redeploys the code in
place (`examples/aws-lambda-archive`):

```pkl
import "picklr:/archive/Archive.pkl"

resources {
  new Archive.File {
    name = "handler"
    outputPath = "build/handler.zip"
    sourceDir = "src"
    excludes { "*.md"; "tests" }
  }
}

aws {
  functions {
    new Lambda.Function {
      name = "hello"
      functionName = "hello"
      runtime = "python3.12"
      handler = "index.handler"
      role = "ptr://aws:IAM.Role/hello/arn"
      code = "ptr://archive_file/handler/output_path"
      codeSha256 = "ptr://archive_file/handler/output_base64sha256"
    }
  }
}
```

## HTTP Provider

The http provider makes HTTP requests while planning, through its
`http_data` data source (`picklr:/http/Http.pkl`'s `Request`, added to
`data`). It needs no settings. Every plan requests the URL again, so a
changed response shows up as changes to whatever references it.

`url` is requested with `method` (default `GET`), `requestHeaders` and
`requestBody`, within `requestTimeoutSeconds` (default 30). A status outside
`expectedStatusCodes` (default `200`) fails the plan with the status and the
start of the response body; connection failures and unexpected 5xx responses
are retried `retries` times (default 2) first. `caCertificate` adds a PEM
certificate authority to trust, and `insecure` skips verification.
Attributes: `status_code`, `response_body` (empty when the body isn't UTF-8
text), `response_body_base64`, `response_headers` (names to values joined
with `, `) and `url`. Headers and responses are recorded in plans and state,
so read tokens from the environment and keep state private.

```pkl
import "picklr:/http/Http.pkl"

local latest = new Http.Request {
  name = "latest"
  url = "https://releases.example.com/app/latest"
  requestHeaders { ["Accept"] = "text/plain" }
}
data { latest }

resources {
  // A reference must be the whole value, not part of a string.
  new File.File {
    name = "version"
    path = "out/app-version"
    content = latest.output("response_body")
  }
}
```

`decode = "json"` or `"yaml"` parses the body into the `decoded` attribute,
so a configuration can reference fields by path; a body that doesn't parse
fails the plan (without retrying). YAML must be one document with string
keys.

```pkl
local release = new Http.Request {
  name = "release"
  url = "https://api.github.com/repos/example/app/releases/latest"
  decode = "json"
}
data { release }
outputs { ["latest_tag"] = release.output("decoded.tag_name") }
```

## External Provider

The external provider runs a program while planning to look something up,
through its `external_data` data source (`picklr:/external/External.pkl`'s
`Program`, added to `data`). It needs no settings.

`program` is the command and its arguments (looked up on PATH, or a path
relative to `workingDir`). It gets `query` as a JSON object on stdin and
must print a JSON object whose values are all strings, recorded as the
`result` attribute; reference a value as `result.<key>`. A non-zero exit
fails the plan with the program's stderr, and so does output that isn't a
flat object of strings; `timeoutSeconds` (default 60) limits the run. Every
plan runs the program again, so it should only read.

```pkl
import "picklr:/external/External.pkl"

local ami = new External.Program {
  name = "ami"
  program { "python3"; "scripts/latest_ami.py" }
  query { ["family"] = "web" }
}
data { ami }

aws {
  instances {
    new EC2.Instance { name = "web"; ami = ami.output("result.id"); instanceType = "t3.micro" }
  }
}
```

With `resultFormat = "json"` the program may print any JSON value instead
(nested objects, arrays, numbers, booleans), recorded as `result_json`;
reference parts of it by path, e.g. `output("result_json.subnets[0].id")`.

## Cloud-init Provider

The cloudinit provider renders cloud-init user data while planning, through
its `cloudinit_config_data` data source (`picklr:/cloudinit/CloudInit.pkl`'s
`Config`, added to `data`). It needs no settings.

Each of `parts` has `content`, a `contentType` (`text/cloud-config`,
`text/x-shellscript` (the default), `text/cloud-boothook`,
`text/part-handler`, `text/upstart-job`, `text/x-include-url` or
`text/jinja2`), and optionally a `filename` and a `mergeType`. They are
rendered as a MIME multipart archive with a fixed boundary, so the same
parts always render the same text, then gzipped and base64-encoded (`gzip`
and `base64Encode`, both on by default, as EC2 user data expects; gzip needs
base64). `raw` renders a single part's content without the archive. The
text is the `rendered` attribute.

```pkl
import "picklr:/cloudinit/CloudInit.pkl"

local userData = new CloudInit.Config {
  name = "web"
  parts {
    new { contentType = "text/cloud-config"; content = read("cloud-config.yaml").text }
    new { content = read("bootstrap.sh").text }
  }
}
data { userData }

aws {
  launchTemplates {
    new EC2.LaunchTemplate {
      name = "web"
      imageId = "ami-0abcdef1234567890"
      instanceType = "t3.micro"
      userData = userData.output("rendered")
    }
  }
}
```

## DNS Provider

The dns provider looks up DNS records while planning, through data sources
in `picklr:/dns/Dns.pkl`. It asks the system resolver unless the `dns`
block names a server (host:port; UDP, then TCP for a truncated answer),
which makes lookups reproducible, e.g. against a split-horizon resolver:

```pkl
dns { server = "10.0.0.2:53" }
```

Another configuration of the provider takes its settings from `providers`,
e.g. `providers { ["dns.public"] { ["server"] = "1.1.1.1:53" } }` with
`providerAlias = "public"` on a data source. Results are sorted, so an unchanged record set reads the same
every time; a name that doesn't exist fails the plan.

### dns_a_record_data and dns_aaaa_record_data

`Dns.ARecord` and `Dns.AaaaRecord` record a `host`'s IPv4 and IPv6
addresses as `addrs`.

```pkl
import "picklr:/dns/Dns.pkl"

local api = new Dns.ARecord { name = "api"; host = "api.example.com" }
data { api }
outputs { ["api_ip"] = api.output("addrs[0]") }
```

### TXT, CNAME, MX, NS and SRV lookups

| Class | Type | Attributes |
|-------|------|------------|
| `Dns.TxtRecordSet` | `dns_txt_record_set_data` | `records` (sorted) |
| `Dns.CnameRecord` | `dns_cname_record_data` | `cname` (with a trailing dot; the name itself when it has no CNAME) |
| `Dns.MxRecordSet` | `dns_mx_record_set_data` | `mx`: `preference` and `exchange`, by preference |
| `Dns.NsRecordSet` | `dns_ns_record_set_data` | `nameservers` (sorted) |
| `Dns.SrvRecordSet` | `dns_srv_record_set_data` | `name`, and `srv`: `priority`, `weight`, `port`, `target`, by priority then highest weight |

All but `SrvRecordSet` take `host`; `SrvRecordSet` takes `service`, `proto`
and `domain` (without underscores) and looks up
`_<service>._<proto>.<domain>`.

```pkl
local mail = new Dns.MxRecordSet { name = "mail"; host = "example.com" }
local sip = new Dns.SrvRecordSet { name = "sip"; service = "sip"; proto = "tcp"; domain = "example.com" }
data { mail; sip }
outputs { ["primary_mx"] = mail.output("mx[0].exchange") }
```

## Null Provider

The null provider is a testing/no-op provider. It doesn't manage any real infrastructure but follows the full provider lifecycle. Useful for:

- Learning Picklr without cloud credentials
- Testing configuration and state management
- CI pipeline validation

### Resource Type

`null_resource` — accepts arbitrary `triggers` properties.

### Example

```pkl
resources {
  new {
    type = "null_resource"
    name = "example"
    provider = "null"
    properties {
      ["triggers"] = new Mapping {
        ["timestamp"] = "2025-01-01"
      }
    }
  }
}
```

## Cross-Resource References

Resources can reference attributes from other resources using the `ptr://` protocol:

```
ptr://<resource-type>/<name>/<attribute>
```

`<resource-type>` is the resource's full type, such as `aws:EC2.Vpc`, `docker_container` or `null_resource`. Rather than writing the string by hand you can call `output()` on a resource object, for example `vpcId = mainVpc.output("id")`.

References are resolved at apply time from the state. The engine automatically determines dependency ordering from these references.

### Examples

```pkl
// Reference a VPC ID
subnetVpcId = "ptr://aws:EC2.Vpc/main/id"

// Reference an S3 bucket ARN
bucketArn = "ptr://aws:S3.Bucket/logs/arn"

// Reference a security group ID
sgId = "ptr://aws:EC2.SecurityGroup/web/id"
```

## Provider Plugins

A provider that isn't compiled into Picklr runs as a plugin: a separate
executable named `picklr-provider-<name>` that serves the same gRPC provider
service over [go-plugin](https://github.com/hashicorp/go-plugin). When a
resource names a provider Picklr doesn't have built in, Picklr looks for the
plugin in:

1. `.picklr/plugins/` in the project directory
2. each directory in `PICKLR_PLUGIN_PATH` (separated like `PATH`)
3. `PATH`

The plugin is started for the command and stopped when it ends. Anything it
writes to stderr is logged at debug level (`--log-level debug`).

### Required providers

A configuration can say where its plugins come from, so a fresh checkout
can fetch them:

```pkl
requiredProviders {
  ["file"] {
    source = "https://example.com/releases/v1.2.0/picklr-provider-file_{os}_{arch}.tar.gz"
    checksums {
      ["linux_amd64"] = "9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08"
    }
  }
}
```

`source` is an `https:`, `http:` or `file:` URL, or a path relative to the
configuration, naming the executable itself or a `.tar.gz`, `.tgz` or `.zip`
archive that holds `picklr-provider-<name>`. `{os}` and `{arch}` become the
platform (`linux`, `darwin`, `windows`; `amd64`, `arm64`). `checksums` holds the
SHA-256 of the download per platform. `picklr providers` shows each entry's
source.

`picklr providers install` (which `picklr init` runs too) downloads each one
into `.picklr/plugins`, refuses a download whose checksum differs, and records
the executable in `.picklr/providers.lock`. A platform with no checksum is
trusted on first install, and the command prints the checksum to add. An
installed plugin is kept unless `--upgrade` is given, so commit
`.picklr/providers.lock` and leave `.picklr/plugins` out of version control.
Other commands that need a required plugin that isn't installed say to run
`picklr providers install`, and a lock mismatch on one offers
`picklr providers install --upgrade <name>`.

### Plugin checksums

The first time a project uses a plugin, Picklr records the executable's SHA-256
in `.picklr/providers.lock` (commit it with your configuration). After that, a
plugin whose checksum differs is refused, so a different binary on the search
path can't silently change what an apply does. After installing a plugin
version you trust, record it:

```bash
picklr providers lock          # Every plugin the configuration and state use
picklr providers lock file     # Just the file provider's plugin
```

While developing a plugin, `PICKLR_PLUGIN_LOCK=off` skips the check.

### Writing a plugin

Implement `ProviderServer` (from `github.com/picklr-io/picklr/pkg/proto/provider`)
and hand it to `plugin.Serve`:

```go
package main

import (
	"github.com/picklr-io/picklr/pkg/plugin"
	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

type myProvider struct {
	pb.UnimplementedProviderServer
}

// Plan, Apply, Read, Delete (and Configure, ReadData) as for a built-in provider.

func main() {
	plugin.Serve(&myProvider{})
}
```

A plugin can serve its own Pkl schema from `GetSchema` (`pkl_schema`), which
configurations then import as `picklr:/plugins/<name>.pkl`; Picklr starts the
plugin to fetch it, checking it against the lock file like any other use:

```pkl
import "picklr:/plugins/file.pkl" as File
```

The schema should import Picklr's base classes as `picklr:/Resource.pkl`.
`picklr providers schema <name>` prints it.

Resource classes for the plugin are ordinary Pkl classes extending
`Resource.Resource` (or `Resource.Data` for data sources) that set `provider` to
the plugin's name and `resourceType` to the type it handles. Settings go in the
configuration's `providers` mapping and reach the plugin's `Configure` as JSON:

```pkl
amends "picklr:/Config.pkl"
import "File.pkl"

providers { ["file"] { ["root"] = "out" } }

resources {
  new File.File { name = "greeting"; path = "greeting.txt"; content = "Hello" }
}
```

[`examples/plugin-file`](../examples/plugin-file) is a complete plugin that
manages local files, with drift detection, import and a data source:

```bash
go build -o .picklr/plugins/picklr-provider-file ./examples/plugin-file
```

It embeds `File.pkl` and serves it from `GetSchema`.

If a plugin process dies during a command (a panic, say), the command fails
with an error naming the plugin and the call it was in, followed by the last
lines the plugin wrote to stderr, which for a Go panic is its message and
stack.

A plugin that can't start gets a specific error: an executable that isn't a
Picklr plugin (it printed something other than the handshake), one that exited
first (with what it wrote to stderr), or one built for another plugin protocol
version, which needs rebuilding against a matching `pkg/plugin`.

To move resources already in state to a provider under another name (say a
plugin replacing one you used before), run
`picklr state replace-provider <old> <new>` and change the configuration to
match.

### Debugging a plugin

Picklr normally starts a plugin for each command, which leaves no time to
attach a debugger. Serve it yourself with `plugin.ServeDebug` instead (the
example plugin does when run with `-debug`):

```go
ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
defer stop()
plugin.ServeDebug(ctx, "file", &fileProvider{}, os.Stdout)
```

Run it under a debugger (`dlv debug ./examples/plugin-file -- -debug`). It
prints a value for `PICKLR_REATTACH_PROVIDERS`:

```bash
export PICKLR_REATTACH_PROVIDERS='{"file":{"protocol":"grpc","protocol_version":1,"pid":4242,"network":"unix","address":"/tmp/plugin123"}}'
picklr plan
```

Picklr then connects to that process instead of starting one, skips the
checksum check, and leaves it running between commands; interrupt it to stop.
The plugin keeps its own working directory, so relative paths resolve from
where you started it.

## Adding a New Provider

To add a provider as a plugin, see [Provider Plugins](#provider-plugins). To
compile a new provider into Picklr:

1. **Create PKL schemas** under `pkg/schemas/<provider>/`
2. **Implement `ProviderServer`** in `providers/<provider>/provider.go`:
   - `GetSchema()` — return the PKL schema
   - `Configure()` — initialize API clients
   - `Plan()` — compare desired vs. current state
   - `Apply()` — execute changes
   - `Read()` — refresh state from the API
   - `Delete()` — remove resources
3. **Register** in `internal/provider/registry.go` `LoadProvider` switch
4. **Add examples** under `examples/`
