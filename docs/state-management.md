# State Management

Picklr tracks the real-world state of your infrastructure in a state file. This document covers how state works, remote backends, locking, encryption, and workspaces.

## How State Works

After each `picklr apply`, Picklr writes a state file that records:

- **Version** — state format version (currently `1`)
- **Serial** — incrementing counter, bumped on every apply
- **Lineage** — UUID generated on `picklr init`, identifies the state's origin
- **Resources** — list of managed resources with their inputs, outputs, and provider
- **Outputs** — key-value outputs defined in your configuration

The state is used during `picklr plan` to compute the diff between your desired configuration and the actual infrastructure.

## Local State

By default, state is stored at `.picklr/state.pkl` relative to your project directory. The file is a valid PKL document that amends the `State.pkl` schema.

Example state file:

```pkl
// Picklr state file
amends "picklr:/State.pkl"

version = 1
serial = 3
lineage = "a1b2c3d4-e5f6-7890-abcd-ef1234567890"

outputs = new {}

resources {
  new {
    type = "aws:S3.Bucket"
    name = "logs"
    provider = "aws"
    inputs {
      ["bucket"] = "my-app-logs"
      ["acl"] = "private"
    }
    inputsHash = "abc123"
    outputs {
      ["id"] = "my-app-logs"
      ["arn"] = "arn:aws:s3:::my-app-logs"
    }
  }
}
```

## Choosing a Backend

Set `backend` in your configuration to keep state somewhere other than `.picklr/state.pkl`. The backends live in `picklr:/Backend.pkl`:

| Backend | Class | Locking |
|---------|-------|---------|
| Local file (default) | `Backend.Local` | lock file next to the state |
| Amazon S3 | `Backend.S3` | DynamoDB table (optional) |
| Google Cloud Storage | `Backend.Gcs` | lock object |
| HTTP | `Backend.Http` | LOCK/UNLOCK requests (optional) |

Every command (`plan`, `apply`, `destroy`, `refresh`, `import`, `taint`, `state`, `show`, `output`, `console`) reads and writes the configured backend. Commands that change state hold the lock for the whole run.

Picklr also records the backend in `.picklr/backend.json` (readable only by you) whenever it evaluates the configuration, so commands still find the remote state while `main.pkl` doesn't evaluate. Keep that file out of version control.

### Changing backends

When the configured backend changes (a different type, or for S3 another bucket, key or endpoint; for GCS another bucket, prefix or endpoint; for HTTP another address; for a local backend another path) while the previous one still holds resources, every command stops with an error instead of starting over from the new backend's empty state (which would recreate everything). Copy the state across with:

```bash
picklr state migrate
```

Changing only how the state is reached, such as credentials, locking, encryption, retries or TLS settings, isn't a backend change.

It copies the current workspace's state from the previous backend (the local file, if none was configured) to the new one and records the new backend. It refuses to overwrite other state already in the new backend unless you pass `--force`. The previous copy is left in place.

To move state by hand, `picklr state pull > state.pkl` prints the current state and `picklr state push state.pkl` writes a file to the configured backend. `push` refuses state from another lineage or with an older serial unless you pass `--force`.

## Remote State: S3 Backend

For team workflows, store state in S3 with optional DynamoDB-based locking.

### Configuration

```pkl
amends "picklr:/Config.pkl"
import "picklr:/Backend.pkl"

backend = new Backend.S3 {
  bucket = "my-picklr-state"
  key = "prod/state.pkl"
  region = "us-east-1"
  dynamodbTable = "picklr-locks"
  encrypt = true
}
```

| Property | Required | Default | Description |
|----------|----------|---------|-------------|
| `bucket` | Yes | — | S3 bucket name |
| `key` | No | `picklr/state.pkl` | Object key of the state file |
| `region` | No | `us-east-1` | AWS region |
| `dynamodbTable` | No | — | DynamoDB table for state locking |
| `useLockfile` | No | `false` | Lock with a `<key>.lock` object instead of (or as well as) DynamoDB |
| `encrypt` | No | `false` | Enable S3 server-side encryption (SSE-S3) |
| `kmsKeyId` | No | | KMS key ID, ARN or alias to encrypt the state and lock objects with (SSE-KMS); implies `encrypt` |
| `roleArn` | No | | IAM role to assume for S3 and DynamoDB calls |
| `externalId` | No | | External ID the role's trust policy requires |
| `sessionName` | No | `picklr` | Session name for the assumed role |
| `profile` | No | — | Named profile from the shared AWS config |
| `endpoint` | No | — | Custom S3 and DynamoDB endpoint (e.g. an emulator) |

Credentials come from the usual AWS chain (environment, shared config and profile, instance role), not from the `aws` provider block. Workspaces other than `default` store their state at `<key without .pkl>.<workspace>.pkl`.

### Lock File Locking

With `useLockfile = true`, Picklr locks the state with an object next to it, `<key>.lock`, which it creates with an S3 conditional write (`If-None-Match: *`), so only one process can hold it and no DynamoDB table is needed. The object holds the lock ID, who took the lock and when. Picklr deletes it on release only if it is still the one it created. The role needs `s3:PutObject`, `s3:GetObject` and `s3:DeleteObject` on the lock object as well as the state.

```pkl
backend = new Backend.S3 {
  bucket = "my-picklr-state"
  key = "prod/state.pkl"
  useLockfile = true
}
```

When both `useLockfile` and `dynamodbTable` are set, both locks are taken, which helps while moving from one to the other.

With `roleArn` set, the backend assumes that role with STS, using the default credential chain (or `profile`) to do so, and makes every S3 and DynamoDB call with the role's credentials. This is the usual way to keep state in a separate account:

```pkl
backend = new Backend.S3 {
  bucket = "acme-terraform-state"
  key = "network/state.pkl"
  region = "us-east-1"
  useLockfile = true
  roleArn = "arn:aws:iam::111122223333:role/picklr-state"
  externalId = "network"
}
```

The role is assumed when the backend opens, so a role that can't be assumed fails straight away with an error naming it. The backend's role is separate from the AWS provider's credentials.

With `kmsKeyId` set, the state object and the lock object are written with `ServerSideEncryption: aws:kms` and that key, so a bucket policy that requires SSE-KMS accepts them. The role needs `kms:GenerateDataKey` and `kms:Decrypt` on the key. This is encryption at rest by S3, and can be combined with Picklr's client-side encryption below.

### DynamoDB Locking

When `dynamodbTable` is set, Picklr uses a DynamoDB table for distributed locking. Create the table with the following schema:

- **Table name:** your chosen name (e.g., `picklr-locks`)
- **Partition key:** `LockID` (String)

```bash
aws dynamodb create-table \
  --table-name picklr-locks \
  --attribute-definitions AttributeName=LockID,AttributeType=S \
  --key-schema AttributeName=LockID,KeyType=HASH \
  --billing-mode PAY_PER_REQUEST
```

The lock uses a conditional write to prevent concurrent modifications; its `LockID` is the state key. If a lock is stuck, release it with `picklr force-unlock <id>` (see [Releasing a stuck lock](#releasing-a-stuck-lock)).

### S3 Bucket Setup

Recommended bucket configuration:

```bash
aws s3 mb s3://my-picklr-state --region us-east-1

# Enable versioning for state history
aws s3api put-bucket-versioning \
  --bucket my-picklr-state \
  --versioning-configuration Status=Enabled
```

## Remote State: GCS Backend

```pkl
backend = new Backend.Gcs {
  bucket = "my-picklr-state"
  prefix = "prod"
}
```

| Property | Required | Default | Description |
|----------|----------|---------|-------------|
| `bucket` | Yes | — | GCS bucket name |
| `prefix` | No | `picklr` | Folder of the state object (`<prefix>/state.pkl`) |
| `credentials` | No | — | Service account key file; otherwise Application Default Credentials |
| `endpoint` | No | — | Custom JSON API endpoint (e.g. fake-gcs-server); `STORAGE_EMULATOR_HOST` also works |

Locking creates `<prefix>/state.pkl.lock` with a create-only precondition, so a second writer fails until the first finishes. If a lock is stuck, release it with `picklr force-unlock <id>`. Workspaces other than `default` use `<prefix>/state.<workspace>.pkl`. Turn on object versioning on the bucket to keep state history.

## Remote State: HTTP Backend

```pkl
backend = new Backend.Http {
  address = "https://state.example.com/projects/app"
  lockAddress = "https://state.example.com/projects/app"
}
```

Picklr GETs the state from `address` and writes it with `updateMethod` (POST by default). When `lockAddress` is set, it sends `lockMethod` (LOCK) with a JSON lock description before changing state and `unlockMethod` (UNLOCK) to `unlockAddress` (default: `lockAddress`) afterwards; writes made under a lock carry `?ID=<lock id>`. A 423 or 409 answer to LOCK means someone else holds the lock. Basic auth comes from `username`/`password` or `PICKLR_HTTP_USERNAME`/`PICKLR_HTTP_PASSWORD`.

Servers that want a token or another header get it from `headers`, or from `PICKLR_HTTP_HEADER_<NAME>` environment variables, which keep tokens out of `main.pkl` (`_` in the name becomes `-`, so `PICKLR_HTTP_HEADER_X_API_KEY` sends `X-Api-Key`; a header set in `headers` wins):

```pkl
backend = new Backend.Http {
  address = "https://gitlab.example.com/api/v4/projects/42/terraform/state/app"
  headers { ["X-Team"] = "infra" }
}
```

```bash
export PICKLR_HTTP_HEADER_AUTHORIZATION="Bearer $STATE_TOKEN"
```

For a server with a certificate from a private CA, set `caCertificate` to a PEM file of the CA (trusted besides the system's). For mutual TLS, set `clientCertificate` and `clientPrivateKey` to PEM files. `skipCertVerification = true` accepts any server certificate; use it only for testing, because anyone on the network path could then read and change the state.

Requests that can't connect, or get a 429 or 5xx answer, are retried `retryMax` times (default 2), waiting `retryWaitMin` seconds (default 1) and doubling each time up to `retryWaitMax` (default 30), or as long as a `Retry-After` header asks within that limit. A lock refused with 423 or 409 isn't retried here: `--lock-timeout` decides how long to wait for a lock.

This is the protocol of Terraform's http backend, but the state is Pkl text, so the server must store the body as it receives it.

## File permissions

State files, state backups, saved plans (`plan -o`) and the audit log can hold secrets, so Picklr writes them readable only by their owner (mode `0600`). State and plan files are written to a temporary file and renamed into place, so a crash never leaves one half-written, and a file created with a looser mode by an older version is tightened the next time it is written.

## State Encryption

Picklr supports client-side AES-256-GCM encryption for state files. This works with both local and remote backends.

### Enabling Encryption

Set the `PICKLR_STATE_ENCRYPTION_KEY` environment variable to a passphrase:

```bash
export PICKLR_STATE_ENCRYPTION_KEY="a long passphrase from your secrets manager"
picklr apply
```

The key must be provided on every operation. If the key is missing when reading an encrypted state, Picklr will return an error.

To keep the key out of the environment, put it in a file and set `PICKLR_STATE_ENCRYPTION_KEY_FILE` to its path instead (a trailing newline is ignored). This suits secrets mounted as files, such as Kubernetes or Docker secrets. Setting both is an error. `state rekey` reads the old key from `PICKLR_STATE_ENCRYPTION_KEY_OLD_FILE` the same way.

```bash
export PICKLR_STATE_ENCRYPTION_KEY_FILE=/run/secrets/picklr-state-key
picklr apply
```

Encrypted state files start with `# PICKLR_ENCRYPTED_STATE v2`, followed by base64 of a random 16-byte salt, the nonce and the ciphertext. The AES-256 key is derived from the passphrase and the salt with PBKDF2-SHA256 (600,000 iterations), so every character of the passphrase counts, whatever its length. Decrypted state is only ever held in memory.

Saved plans (`picklr plan -o plan.json`) are encrypted the same way while the key is set, because they keep the real values of sensitive properties for `apply`. `apply`, `show` and `policy-check` decrypt them with the key, and refuse an encrypted plan without one. A plan saved with `plan --json > plan.json` is the masked plan and is never encrypted.

Files written by Picklr before v0.58 start with `# PICKLR_ENCRYPTED_STATE` alone. That format used the passphrase itself as the key, zero-padded or cut to 32 bytes. Picklr still reads it, and writes the v2 format the next time it writes the file.

### Checking Encryption

`picklr state encryption` reports, for the current workspace's state and each backup, whether it is plain text, v1 or v2, and whether the current key opens it. With `--check` it fails unless every file is v2 and opens with the key (or, with no key set, is plain text), so CI can confirm that a rotation reached everything. `--json` prints the report. Add `--all-workspaces` to report every workspace the backend holds; `--check` then fails if any of them fails, naming those workspaces, and `--json` prints an array of reports.

```bash
$ picklr state encryption
Workspace "default", encryption key set.
  state      v2       ok
  backup 12  v1       legacy v1 format
Run 'picklr state rekey' to rewrite these with the current key (see 'picklr state rekey --help').
```

### Key Management

- Use a long random passphrase and store it in a secrets manager (AWS Secrets Manager, HashiCorp Vault, etc.)
- Rotate the key with `picklr state rekey`, once per workspace. It reads the state and its local backups with the old key and writes them with the new one, under the state lock, keeping the serial:

  ```bash
  PICKLR_STATE_ENCRYPTION_KEY_OLD="$OLD" PICKLR_STATE_ENCRYPTION_KEY="$NEW" picklr state rekey
  ```

  Leave `PICKLR_STATE_ENCRYPTION_KEY_OLD` unset to encrypt state that is plain text so far. Pass `--decrypt` (with only the old key set) to turn encryption off. Saved plans aren't rewritten: save them again to use the new key.

  `--all-workspaces` rekeys every workspace the backend holds, each under its own lock. Workspaces whose state the new key already opens are skipped, so an interrupted rotation can simply be run again.

## State Backups

Before a command first writes state (apply, destroy, refresh, import, taint,
`state rm`, `state mv`, `state push` and the rest), Picklr keeps a copy of the
state it is about to replace in `.picklr/backups/<workspace>/state-<serial>.pkl`,
whichever backend holds the state. A command that writes several times, like
apply, keeps only the state it started from, and an empty state is not kept.
Backups of encrypted state are encrypted with the same key. The newest 10
backups of each workspace are kept; set `PICKLR_STATE_BACKUPS` (or the
`--backups` flag, which wins) to another number, or to `off` (or `0`) to keep none.

```bash
picklr state backups              # serial 12  2026-12-24 15:02:11  4 resource(s) ...
picklr state restore 12           # Make backup 12 the current state (asks first; --auto-approve)
```

`state restore` writes the backup as the current state under a new serial, so plans
saved earlier are refused as stale, and backs up the state it replaces, so it can be
undone. It changes only state: run `picklr plan` to see how the restored state
differs from your infrastructure. A backup of another state (a different lineage)
needs `--force`.

Backups can hold secrets, like the state itself: keep `.picklr/backups/` out of
version control unless you commit state on purpose.

## State Locking

### Local Locking

Local state uses file-based locking (`.picklr/state.pkl.lock`). The lock file holds a lock ID, the process and host that took it, and a timestamp. A lock is cleared automatically only when the process that took it ran on the same host and has exited (for example after a crash or `kill -9`); a lock whose holder is still running is never taken over, however long the run takes. A lock taken on another host (a shared or network directory) stays until `picklr force-unlock <id>`. Lock files written by versions before 0.63, which don't record the host, are cleared once they are over a day old.

### Remote Locking

The S3 backend locks with a lock object (`useLockfile`) or a DynamoDB table (`dynamodbTable`; see above). With neither, no locking is performed — this is safe for single-operator use but not recommended for teams. The GCS backend always locks with a lock object, and the HTTP backend locks when `lockAddress` is set. Commands that take the lock then print a warning saying so (an HTTP backend without `lockAddress` does too); `--lock=false` runs print their own warning instead.

### Conditional Writes

The S3 and GCS backends also make every write conditional on the state the command read: S3 with `If-Match` on the object's ETag (`If-None-Match: *` when there was no state yet), GCS with `ifGenerationMatch`. If another process replaced the state in between, which can only happen without locking or with `--lock=false`, the write is refused with "state was changed by another process since this command read it" and nothing is overwritten. Run the command again to plan against the new state.

### Waiting for a lock

By default a command that finds state locked fails at once. In CI, where pipelines can overlap, pass `--lock-timeout` (e.g. `--lock-timeout 5m`, or set `PICKLR_LOCK_TIMEOUT=5m` for the whole pipeline): the command retries every second until the lock is free or the time is up.

### Releasing a stuck lock

A command that finds state locked says who holds the lock and since when, and gives its ID:

```
Error: state is locked by another process (pid 4242 on ci@runner-7, since 2026-12-19T10:00:00Z).
If no picklr command is running, release it with: picklr force-unlock 1b2c...
```

`picklr state lock-info` shows whether the state is locked, where the lock lives, and its ID, holder and start time (local, S3 and GCS backends; `--json`, and `--check` to exit 1 while it is locked).

`picklr force-unlock <id>` releases that lock on any backend, after asking for confirmation (`--force` skips it). It only removes the lock with that ID, so it can't release a lock someone took in the meantime. Make sure the other command really has stopped: two writers can corrupt state.

## Workspaces

Workspaces allow multiple isolated state environments within a single project (e.g., `dev`, `staging`, `prod`).

```bash
picklr workspace new staging
picklr workspace select staging
picklr apply                    # Applies to staging state
picklr workspace select default
picklr apply                    # Applies to default state
```

Each workspace gets its own state file:
- Default: `.picklr/state.pkl`
- Named: `.picklr/state.<name>.pkl`

With the S3 and GCS backends the workspace name goes into the key the same way (`prod/state.staging.pkl`), and a local `path` gets the same suffix. The workspace commands work against the configured backend: `workspace list` lists the state objects next to the default key, so everyone sharing the bucket sees the same workspaces. The HTTP backend has a single state per address, so it doesn't support workspaces.

### Workspace Commands

```bash
picklr workspace list           # Show all workspaces
picklr workspace show           # Show current workspace
picklr workspace new <name>     # Create workspace
picklr workspace select <name>  # Switch workspace
picklr workspace delete <name>  # Delete workspace and its state (--force if it still has resources)
```

## Drift Detection

Use `--refresh` with `plan` or `apply` to detect drift between state and real infrastructure:

```bash
picklr plan --refresh
```

Picklr calls each provider's `Read()` method for every resource in state:

- A resource that no longer exists is dropped from state, so the plan creates it again.
- An attribute that was changed outside of Picklr is reported with its recorded and live values, and the live value replaces the recorded one. The plan then shows an in-place update that puts your configured value back.

`picklr refresh` does the same and saves the result to state without planning. It also reads every data source in state again, with the settings recorded at the last apply, and records what changed (plans always read data sources afresh anyway, so this only updates what `state show` and the console see). To review drift before it is recorded, run `picklr plan --refresh-only` (optionally `-o refresh.json`, then `picklr apply refresh.json`) or `picklr apply --refresh-only`, which asks first; neither changes any resource.

The AWS provider checks that every resource type still exists, except `aws:ACM.CertificateValidation` (not a real resource) and `aws:SecretsManager.SecretVersion`, which keep their recorded state on refresh. Resources in a deleting or deleted state count as gone. It also reads back these attributes:

| Resource | Attributes |
|----------|------------|
| `aws:S3.Bucket` | `versioning`, `tags`, `acl` (`private`/`public-read`) |
| `aws:SQS.Queue` | `visibility_timeout`, `message_retention_period`, `delay_seconds`, `receive_message_wait_time_seconds`, `tags` |
| `aws:SNS.Topic` | `display_name`, `tags` |
| `aws:EC2.ElasticIP` | `instance_id` or `network_interface_id` (against the applied association) |
| `aws:IAM.PolicyAttachment` | `users`, `roles` and `groups` (against the applied members) |
| `aws:IAM.Role` | `assume_role_policy`, `tags` |
| `aws:AutoScaling.AutoScalingGroup` | `min_size`, `max_size`, `desired_capacity` (when configured) |
| `aws:ECS.Service` | `desired_count`, `task_definition` (when given as an ARN) |
| `aws:CloudWatch.Alarm` | metric, namespace, threshold, comparison, periods and statistic; `alarm_description`, `dimensions`, `alarm_actions`, `ok_actions`, `treat_missing_data` and `tags` when configured (actions only when given as ARNs) |
| `aws:CloudWatch.Dashboard` | `dashboard_body` (compared as JSON) |
| `aws:DynamoDB.Table` | `billing_mode`; `read_capacity`, `write_capacity`, `ttl_attribute`, `point_in_time_recovery`, `deletion_protection` and `tags` when configured |
| `aws:RDS.Instance` | `instance_class`, `allocated_storage`; `backup_retention_period`, `multi_az`, `deletion_protection`, `publicly_accessible` and `tags` when configured |
| `aws:EC2.SecurityGroup` | `ingress`; `egress` when configured |
| `aws:Route53.RecordSet` | `ttl` and `records` (not alias records) |
| `aws:ELBv2.Listener` | `port`, `protocol`, `default_actions` |
| `aws:ELBv2.TargetGroup` | health check settings when configured |
| `aws:SSM.Parameter` | `value`, `parameter_type`, `tier`; `description` and `tags` when configured |
| `aws:SecretsManager.Secret` | `description` and `kms_key_id` when configured |
| `aws:EC2.Instance` | `instance_type`; `tags` when configured |
| `aws:EFS.FileSystem` | `transition_to_ia`, `transition_to_archive`, `transition_to_primary_storage_class`; `tags` when configured |
| `aws:WAFv2.WebACL` | `default_action`, `rules`, `cloud_watch_metrics_enabled`, `sampled_requests_enabled`; `description`, `metric_name` and `tags` when configured |
| `aws:WAFv2.IPSet` | `addresses`; `description` and `tags` when configured |
| `aws:CloudTrail.Trail` | `enable_logging`, `include_global_service_events`, `is_multi_region_trail`, `enable_log_file_validation`, `is_organization_trail`, `s3_bucket_name`; `s3_key_prefix`, the CloudWatch Logs ARNs and `tags` when configured (not the KMS key) |
| `aws:RDS.DBCluster` | `backup_retention_period`, `preferred_backup_window`, `preferred_maintenance_window`, `deletion_protection` and `tags` when configured (not the password) |
| `aws:Route53.HealthCheck` | `failure_threshold`; `ip_address`, `fully_qualified_domain_name`, `resource_path` and `port` when configured |
| `aws:KMS.Alias` | `target_key_id` (compared with the key applied last when it is a reference) |
| `aws:SecretsManager.SecretPolicy` | `resource_policy` (not `block_public_policy`) |
| `aws:S3.BucketPolicy` | `policy` |
| `aws:S3.BucketLifecycle` | `rules` |
| `aws:S3.BucketNotification` | `lambda_function_configurations` (not when a function ARN is a reference) |
| `aws:ELBv2.LoadBalancer` | `subnets` and `security_groups` (as sets, when not references); `idle_timeout_seconds` and `deletion_protection` when configured |
| `aws:ELBv2.ListenerRule` | `priority`, `conditions`; `actions` when their target groups aren't references |
| `aws:EventBridge.Target` | each target's `Arn` and `Input` (not when the ARN is a reference) |
| `aws:EC2.LaunchTemplate` | the default version's `image_id`, `instance_type`, `key_name`, `user_data` and `security_group_ids` (when not references) |
| `aws:EC2.VpcEndpoint` | `policy` when configured; `route_table_ids`, `subnet_ids` and `security_group_ids` when not references; `tags` when configured |
| `aws:RDS.DBParameterGroup` | `parameters` (the values of parameters set on the group) and `tags` |
| `aws:RDS.DBSubnetGroup` | `description` when configured, `subnet_ids` unless they are references, and `tags` |
| `aws:EC2.Vpc` | `enable_dns_support` and `enable_dns_hostnames` when configured, and `tags` |
| `aws:EC2.NetworkAcl` | `ingress` and `egress` entries (not the default deny-all entries) and `tags` |
| `aws:APIGateway.RestApi` | `description` when configured |
| `aws:Route53.HostedZone` | `comment` when configured |
| `aws:Glue.CatalogDatabase` | `description` and `location_uri` when configured |
| `aws:WAFv2.RuleGroup` | `description`, `cloud_watch_metrics_enabled`, `metric_name`, `sampled_requests_enabled` and `tags` |
| `aws:EC2.RouteTable` | `routes` (compared with the resolved routes recorded at the last apply when they hold references) and `tags` |
| `aws:EC2.TransitGateway` | `description`, the configured options and `tags` |
| `aws:APIGatewayV2.Route` | `route_key`, `authorization_type`, the target or `integration_id` (compared with the applied target when it is a reference), and `authorizer_id` and `operation_name` when configured |
| `aws:APIGatewayV2.Integration` | the configured URI, method, passthrough behavior, connection, payload format version and timeout, unless set by reference |
| `aws:AppConfig.Application` | `description` and `tags` |
| `aws:AppConfig.ConfigurationProfile` | `description`, `retrieval_role_arn` (unless referenced) and `tags` |
| `aws:CodePipeline.Pipeline` | `role_arn`, `artifact_store` and `stages` |
| `aws:EC2.VpcPeeringConnection` | the DNS resolution options it sets and `tags` |
| `aws:ECS.Cluster` | `container_insights` when configured, `capacity_providers` and `default_capacity_provider_strategy` |
| `aws:EC2.InternetGateway` | `vpc_id` (against the applied VPC when referenced) and `tags` |
| `aws:EC2.TransitGatewayAttachment` | `subnet_ids` (against the applied subnets when referenced), the options it sets and `tags` |
| `aws:EFS.MountTarget` | `security_groups` when configured (against the applied groups when referenced) |
| `aws:ElastiCache.ReplicationGroup` | description, `node_type`, failover, Multi-AZ, snapshot settings when configured, and `tags` |
| `aws:EKS.Cluster` | endpoint access (`vpc_config`), `enabled_log_types` and `tags` |
| `aws:EKS.NodeGroup` | `scaling_config`, `labels` and `tags` |
| `aws:IAM.InstanceProfile` | `role` (against the applied role when referenced) |
| `aws:IAM.ServiceLinkedRole` | `description` |
| `aws:IAM.User` | `path` and `tags` |
| `aws:VPN.VpnGateway` | `vpc_id` (against the applied VPC when referenced) and `tags` |
| `aws:Redshift.Cluster` | `node_type`, `cluster_type`; `number_of_nodes` and `tags` when configured (not the password) |
| `aws:APIGatewayV2.Api` | `api_name`, `cors_configuration`, `disable_execute_api_endpoint`; `description` and `tags` when configured |
| `aws:Cognito.UserPool` | `allow_user_self_sign_up`, `mfa_configuration`; `password_policy`, `auto_verified_attributes`, `email_configuration` and `tags` when configured |
| `aws:Cognito.UserPoolClient` | name, OAuth flows and scopes, URLs, identity providers, auth flows and `refresh_token_validity`; access and ID token validity when configured |
| `aws:Cognito.IdentityPool` | `identity_pool_name`, `allow_unauthenticated_identities`; `cognito_identity_providers` and `tags` when configured |
| `aws:OpenSearch.Domain` | the keys of `cluster_config` and `ebs_options` that are configured; `tags` when configured |
| `aws:SNS.Subscription` | `raw_message_delivery`; `filter_policy`, `filter_policy_scope` and `redrive_policy` when configured |
| `aws:CloudFront.Distribution` | `enabled`, `price_class`, `origins`, `default_cache_behavior`; `ordered_cache_behaviors` when configured |
| `aws:Kinesis.Stream` | `retention_period_hours`; `shard_count` and `stream_mode_details` when configured; `tags` when configured |
| `aws:EC2.Volume` | `size`, `volume_type`; `tags` when configured |
| `aws:EC2.Subnet` | `map_public_ip_on_launch`; `tags` when configured |
| `aws:IAM.Policy` | `policy` (the default version's document) |
| `aws:KMS.Key` | `enabled`; `description`, `policy` and `enable_key_rotation` when configured |
| `aws:ECR.Repository` | `image_tag_mutability`, `scan_on_push`; `lifecycle_policy` and `tags` when configured |
| `aws:EventBridge.Rule` | `State`; `ScheduleExpression`, `EventPattern` and `Description` when configured |
| `aws:StepFunctions.StateMachine` | `definition`, `role_arn`; `tags` when configured |
| `aws:Lambda.Function` | `runtime`, `handler`, `role`, `description`, `memory_size`, `timeout`, `environment`, `layers` (as ARNs), `tags` |
| EC2 resources with tags (VPCs, subnets, instances, gateways, route tables, ...) | `tags` |
| RDS clusters, parameter and subnet groups; ElastiCache; Redshift clusters and subnet groups; EKS clusters, node groups, Fargate profiles and add-ons; Glue crawlers, jobs and triggers; Kinesis streams; MSK clusters; OpenSearch domains; EFS file systems; Step Functions state machines; SSM parameters; IAM users | `tags` |
| ACM certificates; API Gateway v2 APIs, stages and domain names; AppConfig applications, environments and configuration profiles; Athena workgroups; CloudTrail trails; Cognito user and identity pools; Global Accelerator accelerators; SES identities and configuration sets; WAFv2 web ACLs, IP sets and rule groups; X-Ray groups and sampling rules; VPN gateways, customer gateways and connections | `tags` |

Changing `tags` on any of these resources is an in-place update, never a replacement.

Only attributes your configuration sets are compared, so tags added to a resource that has no `tags` in its configuration are not drift.

The Docker provider checks that containers, networks, volumes and images still exist, and reads back a container's `image`, `command`, `env`, `labels`, `ports`, `restart`, `memory`, `cpus`, `workingDir` and `user`, a network's `driver`, `internal` and `labels`, and a volume's `driver`. For `env` and `labels` only the keys your configuration sets are compared, since images add their own. A container's restart policy and its `memory` and `cpus` limits change in place (`docker update`), except that removing a limit replaces the container; Docker can't change anything else on an existing object, so the plan after any other drift replaces the resource. Networks and volumes attached to a container aren't compared.

## State Operations

### Inspecting State

Use the interactive console to explore state:

```bash
picklr console
> state.resources
> resource aws:S3.Bucket.logs
> state.outputs
```

### Migrating from Terraform

Convert a Terraform state file to Picklr format:

```bash
picklr migrate-from-terraform path/to/terraform/project
picklr migrate-from-terraform --state-file terraform.tfstate
```

Resources are mapped from Terraform types to Picklr equivalents and written to the current workspace's state, through the configured backend and under the state lock. If that state already holds resources the command refuses, unless `--force` is given. Write the Pkl configuration first: resources it configures are recorded with their configured settings, so the first plan doesn't replace them. `count` and `for_each` instances keep Terraform's names (`web[0]`, `each["key"]`). Then run `picklr refresh` and `picklr plan`.
