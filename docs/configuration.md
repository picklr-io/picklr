# Configuration Guide

Picklr uses [PKL](https://pkl-lang.org/) as its configuration language, providing type safety, modularity, and human-readable infrastructure definitions.

## Configuration Structure

A Picklr configuration file amends the `Config.pkl` schema:

```pkl
amends "picklr:/Config.pkl"

// Provider-specific resource blocks
aws {
  buckets = new Listing { ... }
  instances = new Listing { ... }
}

// Outputs
outputs {
  ["bucket_arn"] = ptr("aws:S3.Bucket/logs/arn")
}
```

## Resources

Resources are the core building blocks. Each resource has:

| Field | Type | Description |
|-------|------|-------------|
| `type` | String | Resource type (e.g., `aws:S3.Bucket`) |
| `name` | String | Unique name within the type |
| `provider` | String | Provider name (e.g., `aws`, `docker`, `null`) |
| `properties` | Mapping | Resource-specific configuration |
| `dependsOn` | Listing<String> | Explicit dependency addresses |
| `lifecycle` | Lifecycle? | Lifecycle rules |
| `timeout` | String? | Per-resource timeout (e.g., `"10m"`) |

### Typed Resources

Provider schemas define typed resource classes. Using typed resources gives you autocompletion and compile-time validation:

```pkl
import "picklr:/aws/S3.pkl"

new S3.Bucket {
  name = "logs"
  bucket = "my-app-logs"
  acl = "private"
}
```

### Generic Resources

You can also define resources generically with explicit properties:

```pkl
new {
  type = "null_resource"
  name = "example"
  provider = "null"
  properties {
    ["key"] = "value"
  }
}
```

## Dependencies

### Implicit Dependencies

Picklr automatically detects dependencies from `ptr://` references. If resource B references an attribute of resource A, B depends on A:

```pkl
new EC2.Subnet {
  name = "public"
  vpcId = "ptr://aws:EC2.Vpc/main/id"  // Implicit dependency on Vpc.main
}
```

### Changes to referenced resources

When a resource is created or replaced, its attributes get new values, so a reference to it is *known after apply*. Picklr plans every resource referencing it again with those attributes changed, even though its configuration hasn't, and the provider decides whether that is an in-place update or a replacement:

```
  # aws:ECS.Service.web will be updated in-place
      ~ task_definition = "ptr://aws:ECS.TaskDefinition/web/arn" -> "(known after apply)"
```

A dependent that is replaced in turn re-plans its own dependents. When a resource and resources depending on it are all replaced, apply destroys them first, dependents before the resources they depend on (as `destroy` does), and then creates them in dependency order, so AWS never sees a VPC deleted while its subnets still exist. Replacements with `createBeforeDestroy` keep their order. A reference to a resource that is only updated in place keeps its value and doesn't re-plan anything. Explicit `dependsOn` only orders resources.

### Checking references

A reference must name an attribute the resource has: its outputs (IDs, ARNs and so on, as `picklr state show` lists them) or its configured properties. When the referenced resource already exists and isn't changing, `plan` fails on an attribute it doesn't have and lists the ones it does; for a resource being created, apply refuses to send a reference that didn't resolve.

### Explicit Dependencies

Use `dependsOn` for dependencies that aren't captured by references:

```pkl
new {
  type = "null_resource"
  name = "step2"
  provider = "null"
  dependsOn = new Listing { "null_resource.step1" }
  properties { ["triggers"] = new Mapping { ["order"] = "second" } }
}
```

## Data sources

Data sources read existing infrastructure that Picklr doesn't manage, so resources can use it. List them under `data` and reference what they find with `output()`, like a resource:

```pkl
import "picklr:/null/Resource.pkl" as Null

local settings = new Null.Data { name = "settings"; values { ["version"] = "2" } }

data { settings }

resources {
  new Null.Resource { name = "app"; triggers { ["version"] = settings.output("version") } }
}
```

Every plan reads each data source again, after the resources and data sources it references. References to data sources resolve while planning, so the plan shows the values they found, and a lookup that finds something new is a change to the resources and outputs that use it. State records what each data source read (`data`); a saved plan keeps its reads, and apply records them, even when nothing else changes ("Recorded what N data source(s) read"). A data source that references a resource being created or replaced (or another data source read during apply) can't be read while planning: the plan shows it as `<= data ... will be read during apply`, what it finds is `(known after apply)`, and apply reads it after the resources it references and before the ones that use it. A data source whose `dependsOn` names a resource with any change (created, updated or replaced) is read during apply the same way, after that change. The plan summary counts these reads (`Read: N`, and `read` in `plan --json` and `apply --json` summaries), and apply ends with `Data sources read: N.`

A reference can also name a value inside an attribute: `subnets.output("ids[0]")` for a list element, `vpc.output("tags.Name")` for a map key, and `vpc.output("tags[\"app.io/name\"]")` for a key with dots or slashes. This works for resources and data sources alike.

`null_data` (`Null.Data`) reads back the `values` it is given, as attributes and as `values`; it is for trying things out and for tests.

### Other configurations' outputs

`picklr:/picklr/RemoteState.pkl` reads another Picklr configuration's state, so one configuration can use what another manages: a network configuration's VPC in an app configuration, for example.

```pkl
import "picklr:/Backend.pkl"
import "picklr:/picklr/RemoteState.pkl"

local network = new RemoteState.State {
  name = "network"
  backend = new Backend.S3 { bucket = "my-picklr-state"; key = "network/state.pkl" }
  workspace = "prod"                      // default "default"
  defaults { ["vpc_id"] = "vpc-pending" } // until the network is applied
}

data { network }

resources {
  new EC2.Subnet { name = "app"; vpcId = network.outputValue("vpc_id") }
}
```

- `backend` takes the same classes as the configuration's own [`backend`](state-management.md); a `Backend.Local` path is relative to this configuration (e.g. `"../network/.picklr/state.pkl"`). Credentials and the encryption key are the ones this run has.
- `outputValue("vpc_id")` is short for `output("outputs[\"vpc_id\"]")`. The data source also has `serial`, `lineage` and `workspace`.
- `defaults` supplies outputs the other state doesn't have yet, so this configuration can plan before the other one exists. The state's own outputs win.
- The other state is read like any data source, every plan, without taking its lock or writing it. See [Splitting infrastructure across configurations](remote-state.md) for layout, workspaces and ordering.
- The other configuration's `sensitiveOutputs` stay sensitive: they are masked wherever the data source is shown, a resource property that uses one is masked in plans and `state show` (as if listed in `sensitiveProperties`), and an output that uses one becomes a sensitive output. Any data source attribute marked sensitive works the same way.

## Provider configurations

Provider settings normally come from the provider's block (`aws { region = ... }`). For resources in another region or account, add more configurations of the provider and pick one per resource or data source with `providerAlias`:

```pkl
aws {
  region = "us-east-1"
  providerAliases { ["west"] { region = "us-west-2" } }   // other settings inherited
  queues {
    new SQS.Queue { name = "jobs-west"; queueName = "jobs"; providerAlias = "west" }
  }
}
```

Docker takes `providerAliases` too; other providers take alias settings under `providers { ["<provider>.<alias>"] { ... } }`. State records which configuration made each resource; moving a resource to another one replaces it. See [AWS configuration](providers.md#more-than-one-region-or-account) and the `examples/aws-multi-region` example. `picklr providers` lists each configuration, e.g. `aws.west (alias of aws)`.

## Lifecycle Rules

Control how Picklr handles resource changes:

```pkl
new S3.Bucket {
  name = "critical-data"
  bucket = "important-data-bucket"
  lifecycle {
    preventDestroy = true          // Block deletion
    ignoreChanges = new Listing {  // Ignore specific attribute changes
      "tags"
    }
  }
}
```

| Rule | Description |
|------|-------------|
| `preventDestroy` | Refuse any plan that destroys or replaces this resource, including `picklr destroy` and removing it from the configuration |
| `replaceTriggeredBy` | Resources whose changes replace this one |
| `ignoreChanges` | Attributes planned with the values state records, so changing them in the configuration (or outside Picklr, as found by `refresh`) never updates or replaces the resource |
| `postconditions` | What the resource's attributes must be after it is created or updated; a failure fails the resource |

`replaceTriggeredBy` replaces the resource whenever one of the named resources is created, updated or replaced in the same plan, for example to recreate instances when a launch template or a `null_resource` trigger changes. Name each resource by its address or a reference from `output()`; they are planned first, like dependencies, and triggered replacements cascade:

```pkl
new Null.Resource {
  name = "web"
  lifecycle { replaceTriggeredBy { "null_resource.config" } }
}
```

State records `preventDestroy`, so it still holds once the resource leaves the configuration and for `picklr destroy` (`--target` can still destroy other resources). To destroy a protected resource, set `preventDestroy = false` and apply, or drop it from state without destroying it with `picklr state rm`. Turning protection on or off is a change apply records, even when nothing else changes.

Ignored attributes keep whatever value state records: when another attribute changes, apply sends the recorded value for the ignored ones, not the configured value. A resource being created uses the configured values.

`postconditions` test the resource right after apply creates, replaces or updates it, with the same expectations as [checks](#checks) (`equals`, `notEquals`, `matches`, `oneOf`, or set and non-empty) on one `attribute`, named as in a reference (`"status"`, `"tags.Name"`, `"ids[0]"`):

```pkl
new EC2.Instance {
  name = "web"
  lifecycle {
    postconditions {
      new { attribute = "public_ip"; message = "web needs a public IP" }
      new { attribute = "state"; oneOf { "running"; "pending" } }
    }
  }
}
```

A failing postcondition fails that resource like a provider error: the apply exits 1 naming the attribute and why (`postcondition failed for aws:EC2.Instance.web: public_ip: web needs a public IP`), resources that depend on it aren't changed, and state records the resource as it now exists, so the next plan starts from it. Resources the apply doesn't change aren't tested; use [checks](#checks) for assertions that should hold every time.

## Sensitive properties

Plans print every property, so a password in the configuration would end up in terminal and CI logs. List secret properties in `sensitiveProperties` and Picklr prints `(sensitive value)` in their place in `plan` and `apply` output, `plan --json`, `show`, `state show`, the console and refresh's drift report:

```pkl
new SSM.Parameter {
  name = "endpoint"
  parameterName = "/app/endpoint"
  value = "internal.example.com"
  sensitiveProperties { "value" }
}
```

The AWS schemas already mark their secrets: RDS instance and cluster and Redshift master passwords, Secrets Manager secret values, `SecureString` SSM parameter values and SES DKIM signing keys. `sensitiveProperties { ... }` adds to those; `sensitiveProperties = new Listing { ... }` replaces them.

Use the property names the plan shows (the keys of `properties`). State records which properties are sensitive, so a value stays masked until a configuration that no longer lists it has been applied, and outputs of the same name (providers often echo inputs) are masked too. State itself holds the real values, as does a plan saved with `plan -o`, since apply needs them: protect both like any other secret.

## Moving resources

Renaming a resource in the configuration would destroy it and create a new one. A `moved` entry tells Picklr it is the same resource under a new address, so the plan moves it in state instead:

```pkl
moved {
  new { from = "aws:S3.Bucket.logs"; to = "aws:S3.Bucket.audit-logs" }
}
```

```
  # aws:S3.Bucket.logs has moved to aws:S3.Bucket.audit-logs
```

References to the old address recorded for other resources follow the move, so they don't plan an update. A move whose `from` is no longer in state is skipped, so the entry can stay until every workspace has applied it; `to` must be in the configuration. A saved plan carries its moves. `picklr state mv` makes the same change by hand.

## Removing resources from management

To stop managing a resource without destroying it, take it out of the configuration and list its address under `removed`:

```pkl
removed { "aws:S3.Bucket.legacy" }
```

```
  # aws:S3.Bucket.legacy will be removed from state (it is not destroyed)
```

Apply drops it from state and leaves the real resource alone. An address that is still configured is an error, and one that isn't in state is skipped, so the entry can stay until every workspace has applied it. `picklr state rm` does the same by hand.

## Importing existing resources

To manage a resource that already exists, declare it and add an `imports` entry with its ID (the value of the attribute Picklr identifies it by: a bucket's name, a queue's URL, an EC2 resource's ID):

```pkl
imports {
  new { to = "aws:S3.Bucket.logs"; id = "my-existing-logs-bucket" }
}
```

```
  # aws:S3.Bucket.logs will be imported (id: my-existing-logs-bucket)

  # aws:S3.Bucket.logs will be updated in-place
  ...
  Import:  1
```

The plan looks the resource up and plans against what it found, so it shows the import and any in-place update that brings the resource in line with the configuration, instead of creating it. Apply imports it before making the changes. Once imported, the entry is a no-op and can stay. This is the reviewable alternative to `picklr import`.

## Outputs

Outputs expose values from your infrastructure for use by other tools or configurations:

```pkl
outputs {
  ["vpc_id"] = "ptr://aws:EC2.Vpc/main/id"
  ["app_url"] = "https://myapp.example.com"
}
```

Outputs are saved in the state file and displayed after `picklr apply`.

Plans list the outputs that will change under "Changes to Outputs", with `(known after apply)` for values that depend on resources being created or replaced. A change to outputs alone is still a change: apply records it, and `plan --detailed-exitcode` exits 2.

List secret outputs in `sensitiveOutputs`. Apply, `picklr output`, `show` and `plan --json` print `(sensitive value)` for them; `picklr output <name>` prints the one asked for, so scripts can still read it:

```pkl
outputs {
  ["db_password"] = read("env:DB_PASSWORD")
}
sensitiveOutputs { "db_password" }
```

## Checks

`checks` are assertions about your infrastructure that Picklr tests after it changes it. Each names a `value`, usually a reference to a resource attribute, and what it expects of it:

```pkl
checks {
  new { name = "web-running"; value = web.output("status"); equals = "running"; message = "the web server isn't running" }
  new { name = "endpoint"; value = "ptr://aws:RDS.DBInstance/main/endpoint" }  // set and non-empty
  new { name = "region"; value = "ptr://aws:S3.Bucket/logs/region"; oneOf { "eu-west-1"; "eu-central-1" } }
  new { name = "arn"; value = "ptr://aws:IAM.Role/app/arn"; matches = "^arn:aws:iam::" }
}
```

`equals`, `notEquals`, `matches` (a Go regular expression, tested against the value as text) and `oneOf` can be combined, and all must hold; with none, the value must be set and non-empty. `message` replaces the generated description of a failure.

- `plan` tests the checks whose values it knows: ones referring to resources it creates or changes say `known after apply`.
- `apply` tests them all against the new state and prints `Checks: 3 passed, 1 failed.` with a warning for each failure. A failing check doesn't fail the apply, which has already happened; use [postconditions](#lifecycle-rules) for that.
- `--json` output includes the results (see [JSON output](json-output.md#plan)). Values referring to sensitive attributes are never printed.
- `picklr check` tests them against current state at any time (`--refresh` reads the resources first), exiting 1 when any fails: see [the CLI reference](cli-reference.md#picklr-check-path).

## External Properties

Pass values into your configuration at runtime using the `-D` flag, or keep them in a file and pass it with `--prop-file`:

```bash
picklr plan -D environment=prod -D instance_count=3
picklr apply --prop-file prod.props -D instance_count=4
```

A property file holds `key=value` lines (`#` starts a comment) or a JSON object. Environment variables named `PICKLR_PROP_<key>` set properties too, which keeps secrets off the command line and out of process lists:

```bash
export PICKLR_PROP_db_password="$(vault read -field=password secret/db)"
picklr apply
```

Precedence, lowest first: `PICKLR_PROP_*` variables, then `--prop-file` files in order, then `-D`. Every command that evaluates the configuration takes both, so `validate`, `graph`, `destroy` and the `state` commands work on configurations that read properties.

A plan saved with `-o` records the configuration evaluated with those values, so `picklr apply plan.json` needs no `-D`.

Access these in PKL using external properties:

```pkl
const environment: String = read("prop:environment")
```

## Required Picklr version

Pin the Picklr versions a configuration works with, so an older (or much newer) binary refuses it instead of failing in confusing ways or writing state it doesn't understand:

```pkl
requiredVersion = ">= 0.39.0, < 1.0.0"
```

Conditions are separated by commas and must all hold. The operators are `=`, `!=`, `>`, `>=`, `<`, `<=` and `~>`: `~> 0.39` allows any 0.x from 0.39, and `~> 0.39.2` allows any 0.39.x from 0.39.2. Every command that loads the configuration checks it, including `destroy`, `refresh` and the `state` commands, which load `main.pkl` for its backend. Development builds (`go build` or `go install` of an untagged commit) skip the check.

## Modules and Reuse

### for_each / count

Expand resources dynamically:

```pkl
new {
  type = "null_resource"
  name = "worker"
  provider = "null"
  count = 3  // Creates worker-0, worker-1, worker-2
  properties {
    ["triggers"] = new Mapping {
      ["index"] = "${count.index}"
    }
  }
}
```

With `for_each`:

```pkl
new {
  type = "aws:S3.Bucket"
  name = "env-bucket"
  provider = "aws"
  forEach = new Mapping {
    ["dev"] = "dev"
    ["staging"] = "staging"
    ["prod"] = "prod"
  }
  properties {
    ["bucket"] = "myapp-${each.value}-assets"
  }
}
```

### Module Schema

Picklr supports a module schema (`Module.pkl`) for creating reusable infrastructure packages:

```pkl
amends "picklr:/Module.pkl"

moduleName = "vpc-network"
moduleVersion = "1.0.0"

input {
  ["cidr_block"] = "10.0.0.0/16"
  ["name"] = "main"
}

resources {
  // VPC, subnets, gateways, etc.
}

output {
  ["vpc_id"] = "ptr://aws:EC2.Vpc/main/id"
}
```

## PKL Project Files

Each Picklr project and example uses a `PklProject` file for PKL dependency resolution:

```pkl
amends "pkl:Project"

package {
  name = "my-infra"
  version = "0.1.0"
  baseUri = "package://example.com/my-infra"
}

dependencies {
  ["picklr-schemas"] {
    uri = "package://github.com/picklr-io/picklr/pkg/schemas"
  }
}
```

## Resource Addresses

Resources are identified by their address: `<type>.<name>`:

- `aws:S3.Bucket.logs`
- `aws:EC2.Instance.web-server`
- `null_resource.example`

Addresses are used in:
- `--target` flags
- `dependsOn` lists
- State lookups
- Plan output

## Timeouts

Set per-resource timeouts to control how long Picklr waits for an operation:

```pkl
new EC2.Instance {
  name = "large-db"
  timeout = "15m"  // Override default 30-minute timeout
  // ...
}
```

The default timeout is 30 minutes. Operations that exceed the timeout are cancelled and treated as failures.
