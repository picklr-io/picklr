# CLAUDE.md

## Project Overview

Picklr is a type-safe Infrastructure as Code (IaC) tool built on Apple's [PKL](https://pkl-lang.org/) configuration language and Go. It provides a declarative way to manage cloud infrastructure with type-safe resource definitions, Git-native state management, and human-readable plans and state files.

**Module path:** `github.com/picklr-io/picklr`
**Go version:** 1.26
**Key dependencies:** pkl-go, aws-sdk-go-v2, docker/docker, cobra, protobuf/gRPC, testify

## Repository Structure

```
cmd/picklr/          # CLI entrypoint (main.go)
internal/
  cli/               # Cobra CLI commands: init, validate, plan, apply, destroy
  engine/            # Core orchestration: plan creation and apply execution
  eval/              # PKL evaluator: loads .pkl configs/state into Go IR structs
  ir/                # Intermediate Representation: Config, Resource, State, Plan types
  provider/          # Provider registry: loads and manages provider instances
  state/             # State manager: reads/writes .picklr/state.pkl files
providers/
  aws/               # AWS provider (S3, EC2, IAM, Lambda, RDS, ECS, etc.)
  docker/            # Docker provider (containers, networks, volumes, images)
  null/              # Null provider (testing/noop)
pkg/
  schemas/           # PKL schema definitions (Config.pkl, Resource.pkl, State.pkl, Plan.pkl)
    aws/             # AWS resource PKL schemas (EC2.pkl, S3.pkl, IAM.pkl, etc.)
    docker/          # Docker resource PKL schemas
    null/            # Null resource PKL schema
  proto/provider/    # Generated protobuf/gRPC code for provider interface
proto/provider/      # Protobuf source: provider.proto
examples/            # Example PKL configurations for all providers
```

## Architecture

### Data Flow

1. **PKL config** (`main.pkl`) is evaluated by `eval.Evaluator` into `ir.Config`
2. **State** (`.picklr/state.pkl`) is loaded by `state.Manager` into `ir.State`
3. **Engine** (`engine.Engine`) compares desired config with current state to produce `ir.Plan`
4. **Providers** implement the `ProviderServer` gRPC interface (Plan/Apply/Read/Delete)
5. **State** is written back after successful apply

### Key Types (internal/ir/)

- `Config` — top-level configuration with resources and outputs
- `Resource` — a single managed resource (type, name, provider, properties)
- `State` — persistent infrastructure state (version, serial, resources, outputs)
- `ResourceState` — state of a single resource (inputs, outputs, hashes)
- `Plan` — execution plan with changes and summary
- `ResourceChange` — a planned action (CREATE, UPDATE, DELETE, REPLACE, NOOP)

### Provider Interface (proto/provider/provider.proto)

All providers implement the `ProviderServer` interface:
- `GetSchema` — returns PKL schema for the provider
- `Configure` — initializes the provider with credentials/config
- `Plan` — compares desired vs. prior state, returns planned action
- `Apply` — executes the planned change, returns new state
- `Read` — refreshes resource state from the real infrastructure
- `Delete` — removes a resource

The registry in `internal/provider/registry.go` maps the compiled-in provider names ("null", "docker", "aws", "archive", "cloudinit", "dns", "external", "http", "local", "random", "time", "tls") to implementations; any other name is loaded as a plugin (`loadPlugin`, `internal/provider/plugins.go`): a `picklr-provider-<name>` executable found by `plugin.Discover` in `.picklr/plugins`, `PICKLR_PLUGIN_PATH`, then PATH, started with hashicorp/go-plugin (`pkg/plugin`: `Serve` for authors, `Start`, `Handshake`; the gRPC client is adapted back to `ProviderServer`). `Execute` calls `plugin.CleanupClients` so no plugin outlives a command. A plugin's calls go through `crashAware` (`pkg/plugin/crash.go`): a call that fails because the process exited returns `ExitedError` with the last stderr lines (`stderrTail`); e2e builds `test/e2e/testdata/crashplugin` to check it. `startError` (`pkg/plugin/start_errors.go`) rewrites go-plugin's start failures (not a plugin, exited early, protocol mismatch). `checkLock` (`internal/provider/lockfile.go`) records each plugin's SHA-256 in `.picklr/providers.lock` on first use and refuses a mismatch until `picklr providers lock` (`internal/cli/providers_lock.go`); `PICKLR_PLUGIN_LOCK=off` skips it (`TestExamples` sets it so planning `examples/plugin-file` writes nothing into the repository). `examples/plugin-file` is an example plugin (a `main` package beside its `File.pkl`, which it embeds and serves from `GetSchema`); e2e builds it into `pluginDir`. Configurations import a plugin's schema as `picklr:/plugins/<name>.pkl`: the evaluator's `schemaFS` (`internal/eval/plugin_schemas.go`) calls the `eval.PluginSchema` hook, which root's `init` sets to `provider.PluginSchema` (starts the plugin, lock-checked, for one `GetSchema`). `plugin.ServeDebug` (`pkg/plugin/debug.go`; the example runs it with `-debug`) serves a plugin standalone and prints a `PICKLR_REATTACH_PROVIDERS` value; `startPlugin` attaches to a provider named there (`plugin.Attach`, no lock check, never killed). Config.pkl `requiredProviders` (`ir.RequiredProvider`: source URL/path with `{os}`/`{arch}`, checksums by platform) is read alone by `Evaluator.LoadRequiredProviders` (an expression, so plugin schema imports aren't loaded); `engine.ValidateConfig` refuses compiled-in names. `provider.Install` (`internal/provider/install.go`) fetches (http(s), file:, relative path), verifies the download against `checksums[Platform()]`, extracts from .tar.gz/.zip, writes `.picklr/plugins/picklr-provider-<name>` atomically and records it in the lock; `picklr providers install` (`internal/cli/providers_install.go`, `--upgrade`, `--json`) and `init` call it via `installProviders`. `provider.Required` (set to `requiredByConfig`, which reads `main.pkl`'s requiredProviders once) makes `startPlugin`'s missing-plugin and lock-mismatch errors point at `providers install`. `picklr providers schema <name>` (`internal/cli/providers_schema.go`) prints it, or lists/prints (`--module`) a compiled-in provider's embedded modules.

### Resource Type Naming

The base PKL class `Resource.Resource` has a `resourceType` field (decoded into `ir.Resource.Type`). For AWS it is derived by reflection as `<provider>:<Module>.<Class>`; Docker and null classes set it explicitly. It is called `resourceType`, not `type`, because several AWS resources have their own `type` attribute. Every resource must have a non-empty `name`; the engine rejects duplicate addresses.

Resource types use a namespaced format: `<provider>:<Service>.<Resource>`
- AWS: `aws:S3.Bucket`, `aws:EC2.Instance`, `aws:IAM.Role`, `aws:Lambda.Function`
- Docker: `docker_container`, `docker_network`, `docker_volume`, `docker_image`
- Null: `null_resource`
- Local: `local_file` (`providers/local`, schemas in `pkg/schemas/local/` (module names quote `local`, a Pkl keyword); `file.go`: atomic write, missing directories created with `directoryMode` (`mkdirAll`, exact permissions), `source` copies a file (AlwaysPlanner: `sourceChanged` plans an UPDATE when the source differs from state's `sha256`, shown as a `noop` diff entry "contents changed"), content hashes in state (`hashes.go`, also on `local_file_data`; refresh adds them to older state), Read reports a deleted file missing and edited content or mode as drift; `local_sensitive_file`, File.pkl's `SensitiveFile`, is the same with masked content and mode 0600), `local_command` (`command.go`: runs on create, `destroyCommand` on destroy (in place), state `exit_code`/`stdout`; failures are a `commandError` whose `Permanent()` makes `engine.IsTransientError` skip the retry) and the `local_file_data` data source (`data.go`; `decode` fills `decoded`)
- Random: `random_string`, `random_password` (the same generator; Random.pkl sets `sensitiveProperties { "result" }`, which masks the output of that name), `random_id` and `random_integer` (`id.go`; `examples/random-values`), `random_uuid` and `random_shuffle` (`uuid_shuffle.go`), `random_pet` (`pet.go`: embedded word lists, `pickWord`), `random_bytes` (`bytes.go`; `base64`/`hex`, both sensitive) (`providers/random`, schemas in `pkg/schemas/random/Random.pkl`; `generators` by type, any change replaces, Read returns state unchanged; `randomChars` in `string.go` uses crypto/rand)
- Time: `time_static`, `time_offset` (`offset.go`: offsets in place from the recorded `base_rfc3339`), `time_rotating` (`rotating.go`: AlwaysPlanner, `rotationDue` makes Plan replace with a `rotation` attribute; rotation settings update in place from the recorded time), `time_sleep` (`sleep.go`: waits on create and, from state `destroy_duration`, in Delete; durations in place; a cut-short wait is a permanent `interruptedError`) (`providers/time`, schemas in `pkg/schemas/time/Time.pkl`; registered as `timeprovider`; `Provider.now` is replaceable in tests; `static.go`: `timestamp` parts in UTC)
- Archive: `archive_file` (`providers/archive`, schema `pkg/schemas/archive/Archive.pkl`; `zip.go`: `entries` from `sources`/`files`/`sourceDir` minus `excludes`, `build` in name order with a fixed timestamp, as a zip or with `type = "tar.gz"` (`buildTarGz`); AlwaysPlanner: `sourcesHash` differing from state replaces, naming `sourceAttributes`; Read reports a deleted or edited zip missing). Lambda functions and layers take `codeSha256` for a string `code` (`examples/aws-lambda-archive`, e2e `TestArchiveLambda_AWS`)
- HTTP: the `http_data` data source (`providers/http`, registered as `httpprovider`, schema `pkg/schemas/http/Http.pkl`; `do` retries connection failures and unexpected 5xx `retries` times, a `permanentError` (other statuses) at once; `decode` json/yaml fills `decoded` through `providers/internal/decode`; e2e `TestHTTPData`, `TestHTTPDecode`)
- External: the `external_data` data source (`providers/external`, schema `pkg/schemas/external/External.pkl`, module name quoted: `external` is a Pkl keyword; query JSON on stdin, a flat JSON object of strings on stdout as `result`, or with `resultFormat = "json"` any JSON as `result_json` (`flatResult`/`decode.Decode`); failures are a permanent `programError`; e2e `TestExternalData`)
- Cloud-init: the `cloudinit_config_data` data source (`providers/cloudinit`, schema `pkg/schemas/cloudinit/CloudInit.pkl`; `multipartArchive` with the fixed `boundary`, then gzip and base64 by default; e2e `TestCloudInitConfig`)
- DNS: the `dns_a_record_data` and `dns_aaaa_record_data` data sources, plus TXT, CNAME, MX, NS and SRV ones (`records.go`, `dns_*_record_set_data`/`dns_cname_record_data`) (`providers/dns`, schema `pkg/schemas/dns/Dns.pkl`; Config.pkl `dns { server }` becomes `providers["dns"]`, which `Configure` turns into a `newResolver`; `lookups` by type, results sorted; unit tests answer from a local `dnsmessage` server, `serve` in `server_test.go`, through `newResolver`)
- TLS: `tls_private_key`, `tls_self_signed_cert` (`cert.go`: `CertConfig.template`, `sign`, `parsePrivateKey`; AlwaysPlanner for certificates, `renewalDue` replaces with a `renewal` attribute inside `earlyRenewalHours`), the `tls_public_key_data` and `tls_certificate_data` data sources (`public_key_data.go`, Tls.pkl `PublicKey`; `certificate_data.go`, `CertificateInfo`, because `Certificate` is the abstract base of the certificate resources), `tls_cert_request` and `tls_locally_signed_cert` (`local_ca.go`; refuses a non-CA signer; `examples/tls-local-ca`, applied by e2e `TestTLSLocalCA`) (`providers/tls`, schemas in `pkg/schemas/tls/Tls.pkl`; registered as `tlsprovider`; any change replaces; `private_key.go`: OpenSSH encoding written by hand (`sshPublicKey`, no x/crypto dependency), checked against `ssh-keygen` in tests when it is installed)

### Resource References (ptr://)

Cross-resource references use the `ptr://` protocol:
```
ptr://<resourceType>/<name>/<attribute>
```
Example: `ptr://aws:EC2.Vpc/my-vpc/id` resolves at apply time from state outputs. The attribute may be a path into nested values (`ids[0]`, `tags.Name`, `tags["a.b"]`; `lookupAttribute`/`lookupIn` in `internal/engine/attr_path.go`); an attribute named exactly that wins.
When planning, a reference to a resource being created or replaced is *known after apply* (`internal/engine/known_after_apply.go`): the engine plans its dependents again with those references replaced by `(known after apply)`, so the provider picks an update or a replacement, and this cascades through replaced dependents. Destroy-first replacements that depend on each other are split (`replace_order.go`): all destroyed in reverse dependency order, then created.
`picklr import` needs the resource in the configuration (`engine.ConfiguredResource`); `Engine.ImportResource` calls provider `Read` with the ID and the configured inputs and no state, which providers treat as an import (AWS `readImport` seeds state from the existence-check key, plus `importOutputs` for commonly referenced types), recording live-overlaid inputs (`import --dry-run` prints the record instead, without the lock). Config.pkl `imports` entries are imported during `CreatePlan` (into the in-memory state) and recorded in `Plan.Imports`, which apply imports again first.
`--target` values are expanded by `expandTargets` (`internal/engine/targets.go`, `ir.MatchAddress` against config and state; no match is an error). `plan`/`apply --replace <address>` sets `Engine.Replace` (addresses, types or patterns, matched against the configuration with `ir.MatchAddress`; no match is an error), planned like a taint without writing state. `taint`/`untaint` (`internal/cli/taint.go`, `taintSelection`) take several addresses, types or patterns (all must match state) and `--dry-run`. `state show` takes several too: one exact address prints an object with `--json`, anything else an array.
`lifecycle.ignoreChanges` attributes are planned with the values state records (`withIgnoredChanges`, `internal/engine/ignore_changes.go`), so they never cause or take part in an update or replacement. `preventDestroy` is recorded in state (`ResourceState.PreventDestroy`); `checkProtectedDeletes` (`internal/engine/prevent_destroy.go`) refuses deletes of protected resources, including `destroy`, and `Plan.Protect` records setting changes on otherwise unchanged resources. `lifecycle.replaceTriggeredBy` targets are DAG edges (`DAG.triggers`); `CreatePlan` replaces a resource when any of them has a change (`ResourceChange.TriggeredBy`).
Data sources (`Resource.Data` in Resource.pkl, Config.pkl `data`, `ir.Config.Data`) are read with the provider `ReadData` RPC in DAG order inside `CreatePlan` (`internal/engine/data.go`); references to them are substituted into resource properties and outputs (`withDataValues`/`substituteData`) before planning, reads go in `Plan.Data`, and apply writes them to `State.Data`. A data source referencing a pending resource, or with `dependsOn` on a resource with any change (`DAG.dependsOn`), becomes a `READ` change (`readData` returns nil), applied by `applyRead`; `resolveReferences` also looks in `State.Data`, and apply records data values in dependents' inputs. `null_data` is the test data source; AWS data sources (`pkg/schemas/aws/Data.pkl`) are read by `dataReaders` in `providers/aws/data_sources.go`; Docker ones (`pkg/schemas/docker/Data.pkl`, `docker_*_data`; `docker_registry_image_data` asks the registry with DistributionInspect, `registryImage`; `docker_container_data` via `containerData`; container `env` accepts numbers and booleans from references, `scalarMap` in `providers/docker/container_env.go`) by `providers/docker/data_sources.go`. `picklr_remote_state` (`pkg/schemas/picklr/RemoteState.pkl`, provider `picklr`: the compiled-in `picklrProvider` stub) is read by the engine (`readRemoteState`, `internal/engine/remote_state.go`) through `Engine.RemoteState`, which the CLI sets to `remoteStateReader` (`state.Open` relative to the configuration, read only); its sensitive outputs become the read's `SensitiveProperties` (`outputs.<name>`, recorded by `DataState`), `sensitiveDataKeys` marks resource properties and outputs that reference sensitive data attributes, and `maskValues` masks such nested paths. Examples must not use data sources: `TestExamples` plans every example without AWS credentials (`examples/remote-state` is the exception: its `picklr_remote_state` has `defaults`; an example of several configurations keeps each in a subdirectory, which `TestExamples` plans too).
Config.pkl `checks` (`ir.Check`, conditions in `ir.Condition`; Pkl `Resource.Condition`) are tested by `engine.EvaluateChecks`/`TestCondition` (`internal/engine/checks.go`): `CreatePlan` stores them in `Plan.Checks` with `Plan.CheckResults` (values of pending resources unknown), and apply re-tests them against the new state (`renderCheckResults`, `checks` in `--json` results); failures are warnings. `lifecycle.postconditions` (`ir.Postcondition`) are tested by `testPostconditions` right after `applyChange` records a created/updated resource; a failure fails it.
`sensitiveProperties` on a resource (recorded as `sensitive` in state) sets `PropertyDiff.Sensitive` (`internal/engine/sensitive.go`); the CLI renders through `maskedPlan`/`maskedState` (`internal/cli/sensitive.go`), while saved plans and state keep real values. AWS schemas set defaults for their secrets (`sensitiveProperties = new Listing {...}`, so a config can add to them). Config.pkl `sensitiveOutputs` flows through `Plan`/`State.SensitiveOutputs`; `picklr output <name>` still prints the value.

### PKL Schema Pattern

Each provider's PKL resources extend `Resource.Resource` and define:
- Fixed `provider` field (e.g., `provider = "aws"`)
- Typed fields for the resource's configuration
- A `properties` mapping that serializes typed fields to key-value pairs for the engine

Example pattern (from `pkg/schemas/aws/S3.pkl`):
```pkl
class Bucket extends Resource.Resource {
  provider = "aws"
  bucket: String?
  acl: String = "private"
  properties = new {
    ["bucket"] = bucket
    ["acl"] = acl
  }
}
```

## CLI Commands

| Command | Description |
|---------|-------------|
| `picklr init` | Creates `.picklr/` directory, `main.pkl` template, empty state file and `.picklr/.gitignore` (`picklrGitignore`) |
| `picklr validate [path]` | Validates PKL configuration syntax and types |
| `picklr plan [path]` | Generates execution plan (diff desired vs. current state) |
| `picklr apply [path]` | Applies changes to infrastructure (with confirmation prompt) |
| `picklr destroy` | Destroys all managed resources in reverse dependency order |
| `picklr check [path]` | Tests Config.pkl `checks` against current state (`internal/cli/check.go`; `--refresh` reads first without writing, `--json`); exits 1 on a failed or untestable check |
| `picklr test [path...]` | Runs test files (`tests/*.pkl` amending `picklr:/Test.pkl`, `ir.TestFile`, `Evaluator.LoadTest`; `internal/cli/test.go`): each run plans the configuration with its `props` (`planTestRun`) and `checkTestExpect` compares `actions`, `outputs` (from `OutputChanges`) and `checks`, or `expectError`; `command = "apply"` runs apply too (`attributes` checked against the new state, `checkTestAttributes`); a file's runs share a throwaway `testState`, destroyed at the end (`destroyTestState`); `--json` (`testReport`) and `--filter`; docs/testing.md; `TestExamples` also runs an example's `tests/` (`examples/null-provider/tests`); exits 1 on a failure |
| `picklr migrate-from-compose [file]` | Converts a Compose file into `main.pkl` for the Docker provider (`internal/compose`: `Interpolate`/`LoadDotEnv`, `Convert` builds a `Project`, `Render` writes Pkl; `LoadFiles` merges several files with Compose's rules (`merge.go`; default file plus `FindOverride`, or `COMPOSE_FILE`); `--profile`/`COMPOSE_PROFILES` drop services no active profile enables (`activeServices`, `Project.Skipped`); `extends` is resolved per file before merging (`docLoader.resolveExtends`, `extends.go`), and file `configs` become read-only bind mounts (`serviceConfigs`), inline (`content`) and `environment` configs and secrets container `uploads` (`Project.inline`, `serviceUploads`; environment values read with `read("env:NAME")`, secret uploads sensitive); Compose names: `<project>_<net>`, `<project>-<svc>-1`, and `-2`... for `scale`/`deploy.replicas` (`replicaNames`, `Project.replicas`; dependents depend on every replica); anonymous volumes become `<project>_<svc>_<path>` volumes (`anonymousVolume`); `x-` keys are ignored; `depends_on` conditions set `wait`/`mustRun` on the dependency, `dependencyConditions`); `environment`/`env_file` in `environment.go` (`serviceEnv`: pass-through entries from `Project.lookup`, env files relative to `Project.dir`); container settings in `internal/compose/settings.go` (`convertSettings`, `deploy.resources` limits, file `secrets`), `build` becomes a `docker_image` the container depends on (`build.go`), `--import` adds Config.pkl `imports` for what exists (`ImportExisting`, asking `docker.Finder`; e2e `docker_compose_import_test.go` adopts a `docker compose up` project); unconverted keys become `Project.Warnings`, written as comments; `-o`, `--stdout`, `--force`, `--json`; docs/docker-compose.md |
| `picklr providers` | Lists providers used by config and state, with setting names, type counts and where each comes from (`provider.Builtin` lists the compiled-in ones; `locatePlugins` finds plugins from the project directory with `provider.PluginDirs(wd)`) |

The global `--chdir <dir>` switches directory first thing in root's `PersistentPreRunE`, so every later relative path resolves there. Commands accept an optional path argument (directory or file). Defaults to `main.pkl` in the current working directory.

## Build and Development

### Building

```bash
go build -o picklr ./cmd/picklr
```

### Running Tests

```bash
go test ./...
```

Test files follow Go conventions (`*_test.go` alongside source). Key test locations:
- `internal/engine/engine_test.go` — plan creation tests with null provider
- `internal/state/state_test.go` — state read/write round-trip tests
- `providers/null/provider_test.go` — null provider Plan/Apply tests
- `internal/eval/evaluator_test.go` — evaluator compilation test (PKL evaluation tests are limited due to local dependency resolution)

Tests use `github.com/stretchr/testify` (assert/require).

### Protobuf Generation

Source: `proto/provider/provider.proto`
Generated output: `pkg/proto/provider/`

```bash
protoc --go_out=. --go_opt=module=github.com/picklr-io/picklr --go-grpc_out=. --go-grpc_opt=module=github.com/picklr-io/picklr proto/provider/provider.proto
# protoc 29.3, protoc-gen-go v1.36.11, protoc-gen-go-grpc v1.6.0 reproduce the checked-in files
```

### Validating Examples

Each example under `examples/` has its own `PklProject` file. Validate with:
```bash
picklr validate examples/<example-name>/main.pkl
```

## Code Conventions

### Go Patterns

- **CLI framework:** Cobra (`github.com/spf13/cobra`). Commands are in `internal/cli/`, registered in `root.go`'s `init()`.
- **Error handling:** Wrap errors with `fmt.Errorf("context: %w", err)`. Return errors up to CLI layer.
- **Provider pattern:** Each provider file handles one AWS service. Apply functions follow `apply<Resource>(ctx, req)` naming. Plan functions follow `plan<Resource>(ctx, req)` naming.
- **JSON marshaling:** Provider data exchange uses JSON-encoded protobuf bytes. Internal config/state use `map[string]any` for dynamic properties.
- **No Makefile:** Build commands run directly with `go build`, `go test`, etc.

### PKL Patterns

- Config files use `amends "../../pkg/schemas/Config.pkl"` to inherit the schema
- Each example has a `PklProject` file for PKL dependency resolution
- The root schemas PklProject is at `pkg/schemas/PklProject`
- Resources are declared under provider-specific blocks (e.g., `aws { buckets = new Listing { ... } }`)

### Adding a New AWS Resource

1. Create/extend the PKL schema in `pkg/schemas/aws/<Service>.pkl` extending `Resource.Resource`
2. Add the typed listing field to `pkg/schemas/aws/Provider.pkl` Config class
3. Add the resource to `allResources` flattening in `Provider.pkl`
4. Add `apply<Resource>` and optionally `plan<Resource>` functions in `providers/aws/<service>.go`
5. Register the resource type in the `Apply` and `Plan` switch statements in `providers/aws/provider.go`; for attributes that can change without recreating the resource, add an entry to `inPlaceUpdaters` in `providers/aws/update.go`
6. Add an example under `examples/`

### Adding a New Provider

A provider can be a plugin instead (see `docs/providers.md`, Provider Plugins, and `examples/plugin-file`). To compile one in:

1. Create PKL schemas under `pkg/schemas/<provider>/`
2. Implement the `ProviderServer` interface in `providers/<provider>/provider.go`
3. Register in `internal/provider/registry.go` LoadProvider switch
4. Add provider config to `pkg/schemas/Config.pkl`

## State Management

- State is stored at `.picklr/state.pkl` relative to the project directory unless the config sets `backend` (`picklr:/Backend.pkl`: Local, S3, Gcs, Http). Config.pkl derives `stateBackend` (string settings) from it; `internal/cli/backend.go` `openState` opens the store via `state.Open` for every command, evaluating `main.pkl` when the command didn't, and records the settings in `.picklr/backend.json` as a fallback. The S3 backend locks with DynamoDB (`dynamodbTable`) and/or a `<key>.lock` object created with `If-None-Match: *` (`useLockfile`; `internal/state/s3_lockfile.go`, like the GCS lock object). `kmsKeyId` writes state and lock objects with SSE-KMS (`setEncryption`). `roleArn` (with `externalId`, `sessionName`) is assumed with STS when the backend opens (`assumeRole`). The HTTP backend sends `headers` (settings `header:<Name>`) and `PICKLR_HTTP_HEADER_<NAME>` variables on every request (`httpHeaders`). Its `do` retries connection failures, 429 and 5xx (`retryMax`, `retryWaitMin`/`retryWaitMax` seconds, `Retry-After`; `retryDelay`). TLS settings (`caCertificate`, `clientCertificate`/`clientPrivateKey`, `skipCertVerification`) go through `httpTLSConfig` (`internal/state/http_tls.go`). S3 and GCS writes are conditional on the ETag/generation the backend last read or wrote (`readVersion`, `internal/state/conditional_write.go`), failing with `ErrStateChanged` instead of overwriting a concurrent writer. `checkBackendChange` (comparing `backendLocation`: type plus bucket/key/prefix/endpoint, address or path, so other settings may change freely) refuses a backend change while the previously recorded backend (local by default) still holds resources; `picklr state migrate` (`internal/cli/state_migrate.go`, also `state pull`/`push`) copies it across. `picklr migrate-from-terraform` (`internal/cli/migrate.go`) writes through `openState` too, in the current workspace under the lock, refusing a state that holds resources unless `--force`; migrated resources `main.pkl` configures are recorded by `engine.AdoptResource` (configured inputs, Terraform attributes as outputs), and instances are named `web[0]`/`each["key"]` (`migratedName`); `--dry-run` skips the lock and write, `--json` prints `migrateResult`. Workspaces suffix the state key (`state.WorkspaceKey`); `PICKLR_WORKSPACE` overrides `.picklr/workspace` in `currentWorkspace` (`workspaceSource` says which, for `workspace list/show --json`); `internal/state/workspaces.go` lists, checks and deletes them for the local, S3 and GCS backends (`objectStore`), which `internal/cli/workspace.go` uses
- State files are PKL that amend the `State.pkl` schema
- The `serial` field increments on each apply
- Resource addresses follow the pattern `<type>.<name>` (e.g., `null_resource.my_test`); parse them with `ir.ParseAddress`, and select them with `ir.MatchAddress` (exact address, a type, or a glob over the address or type) (AWS types contain a dot: `aws:S3.Bucket.logs` is type `aws:S3.Bucket`, name `logs`). `engine.MoveResource` renames a resource in state and rewrites other resources' dependencies and `ptr://` inputs (used by `state mv` and by Config.pkl `moved` entries, which `CreatePlan` applies to state and records in `Plan.Moves` for apply); `removed` addresses are dropped the same way (`ForgetResource`, `Plan.Forget`). `state replace-provider` (`internal/cli/state_replace_provider.go`, `replaceProvider`) rewrites `ResourceState.Provider` (empty counts as null) and moves `State.Providers` settings

## Provider settings

`Config.pkl` derives a `providers` mapping (e.g. `["aws"] { ["region"] = ... }`; AWS also has profile, endpoint, accessKey, secretKey, sharedCredentialsFile) from the provider blocks. The engine calls `Registry.Configure` with it (falling back to the copy persisted in state) before planning; `destroy`, `refresh` and `import` configure from state. The AWS provider resolves region from that setting, then `AWS_REGION`/shared config, then `us-east-1`. `providerAlias` on a resource or data source (`ir.Resource.ProviderAlias`) names another configuration of its provider: the evaluator folds it into `Provider` (`ir.ProviderName`: `aws.west`), so engine, state and registry deal in configuration names; `Registry.LoadProvider` loads `ir.BaseProvider(name)` as a separate instance (plugins start by base name), configured from `providers["aws.west"]` (AWS `providerAliases` in Provider.pkl, unset settings inherited); `validateProviderAliases` (in `ValidateConfig` and `CreatePlan`) refuses an alias without settings. A configured resource whose state records another provider configuration is replaced (`providerMoved`; state without a provider counts as unchanged), the old one deleted through `change.Prior.Provider` (`deletePrior`); plans say so via `providerChange` (`internal/cli/helpers.go`). `picklr providers` shows each configuration (`providerUse.Alias`, `aws.west (alias of aws)`; builtin/plugin lookup by base name); `examples/aws-multi-region` uses an alias.

## Markdown plans

`plan --markdown` and `show <plan-file> --markdown` render through `renderPlanMarkdown` (`internal/cli/markdown.go`; masked, shortened under `markdownLimit`); attribute lines for both renderers come from `changeDiffLines` (`internal/cli/helpers.go`).

## Color

All ANSI color goes through `colorize` (`internal/cli/helpers.go`); root's `PersistentPreRunE` sets `noColor` from `resolveColor` (`internal/cli/color.go`): `--no-color` or `NO_COLOR` off, `FORCE_COLOR` on, otherwise on only when stdout is a terminal.

## JSON output

JSON object documents go through `marshalVersioned` (`internal/cli/json_format.go`; `printJSON` uses it), which puts `format_version` (`jsonFormatVersion`) first; arrays and `output --json` are left alone. `ir.State` has snake_case json tags. Formats are documented in `docs/json-output.md`: bump the minor version when adding fields, the major one when removing or changing them.

## JSON events

`apply`/`destroy --json-events` stream JSON lines through `eventStream` (`internal/cli/json_events.go`; `start`, `resource` per `engine.ApplyEvent`, `result`); `startJSONEvents` sets the command's `--json` flag for quiet output, and `renderApplyResultJSON` writes the `result` line while `jsonEvents` is set. A failed `--json` run prints `renderFailedResultJSON` (the `changeLog` the callback recorded).

## Interrupts

`Execute` runs commands with `interruptContext` (`internal/cli/interrupt.go`): while `makingChanges` marks an apply or destroy as changing (otherwise the first signal cancels at once; `lockState(ctx, b)` stops waiting), the first SIGINT/SIGTERM requests a stop (`engine.WithStop`; apply's between-change checks use `stopErr` and return `engine.ErrInterrupted`), the second cancels the context. Apply and destroy write the partial state with `context.WithoutCancel`. They also save state after each completed change: `saveAsYouGo` (`internal/cli/checkpoint.go`) sets `Engine.Checkpoint`, which apply calls with `ir.State.Clone()` copies, serialized, newest last. `null_resource` `delay` makes a slow resource for tests (`test/e2e/interrupt_test.go`).

## Approval

`apply`, `destroy` and `force-unlock` ask through `confirm` (`internal/cli/confirm.go`): only y/yes goes on; a declined prompt is an error (exit 1), and closed stdin returns `errNoAnswer` naming `--auto-approve`. `--json` needs `--auto-approve` (`requireApprovalFlag`), except when applying a saved plan.

## Audit log

`openState` wraps every backend in `auditedBackend` (`internal/cli/audit.go`), whose `Write` starts the running command's `pendingAudit` entry (`noteAudit`; operation from root's `PersistentPreRunE`, e.g. `state.rm`) and records the serial; `Execute` writes it with `finishAudit`, adding the error if the command failed. Apply and destroy wrap their callbacks in `auditCallback` for per-resource changes; commands that change state without writing it (`workspace delete`, `force-unlock`) call `noteAudit` themselves. A failed apply or destroy bumps the serial of the partial state it writes, so earlier saved plans are stale. `picklr audit` (`internal/cli/audit_cmd.go`) reads it back (`readAuditLog`, `filterAudit`). `auditLogPath` honours `PICKLR_AUDIT_LOG` (a path, or `off` for ""); write failures are a stderr warning.

## Logging

`--log-level` (or `PICKLR_LOG_LEVEL`; `logSettings` in root.go) sets the `slog` level via `logging.Configure`, which rejects unknown levels; logs go to stderr as text, or with `--log-file`/`PICKLR_LOG_FILE` to a file as JSON lines (`Execute` calls `logging.Close`). `Registry.Get` returns providers wrapped in `loggedProvider` (`internal/provider/logging.go`), which logs every RPC at debug; `auditedBackend` logs state reads/writes, `lockState` the lock, `RetryWithBackoff` each retry (warn). AWS SDK calls are logged by the `logAPICalls` middleware (`providers/aws/call_logging.go`, via `config.WithAPIOptions`), never with bodies. Log through `logging.Logger()`.

## State backups

`openState` also wraps every backend in `backedUpBackend` (`internal/cli/backup.go`): before a process's first write to a workspace, the state being replaced is written to `.picklr/backups/<workspace>/state-<serial>.pkl` with `state.Manager` (so it is encrypted like local state), and `pruneBackups` keeps the newest `stateBackupsKept()` (`--backups`, else `PICKLR_STATE_BACKUPS`, else 10; `off`/0 keeps none; `resolveBackups` in root's `PersistentPreRunE`). Empty states aren't kept; a failed backup is a stderr warning. `state backups` lists them and `state restore <serial>` (`internal/cli/state_backup.go`) writes one back under the lock with the next serial, after `confirm` (`--auto-approve`), refusing another lineage without `--force`.

## Private files

Files that can hold secrets (state via `state.Manager`, backups, `plan -o`, `init`'s empty state) are written with `state.WritePrivateFile` (`internal/state/private_file.go`: 0600, temp file + rename, so existing modes are tightened); the audit log is opened with `state.PrivateFileMode` and chmodded. Encryption (`internal/state/encryption.go`) writes the v2 format (`# PICKLR_ENCRYPTED_STATE v2`: PBKDF2-SHA256 key from the passphrase and a per-process random salt, cached in `keyCache`; `EncryptWith`/`DecryptWith` take the passphrase) and still reads v1 (`legacyKey`). The key comes from `state.EncryptionKey` (`internal/state/encryption_key.go`): a `UseKey` override, else `KeyFromEnv`, which reads `PICKLR_STATE_ENCRYPTION_KEY` or the file `PICKLR_STATE_ENCRYPTION_KEY_FILE` names (both set is an error); never read the variable directly. `state rekey` (`internal/cli/state_rekey.go`; `--all-workspaces` sets `PICKLR_WORKSPACE` for each workspace and calls `rekeyWorkspace`, which skips state the new key opens) rewrites state and backups from `PICKLR_STATE_ENCRYPTION_KEY_OLD` to the current key (or `--decrypt`), switching keys with `UseKey` and marking the workspace backed up so the write doesn't read state with the new key. `state encryption` (`internal/cli/state_encryption.go`, `classifyEncryption`; `--all-workspaces` runs `workspaceEncryption` for each) reports each file's format through `state.RawReader` (`ReadRaw`, which every backend implements; their `Read` parses it). Saved plans go through `encodePlanFile`/`decodePlanFile` (`internal/cli/saved_plan.go`), encrypted with the state key when it is set.

## State locking

The local lock file records `pid` and `host`; `lockIsStale` (`internal/state/lock.go`, `processAlive` in `process_unix.go`/`process_windows.go`) clears it only when its holder on this host has exited (host-less legacy files after a day). `state lock-info` (`internal/cli/state_lock_info.go`) reads `state.LockStatus` through `state.InspectLock` (local, S3 lock object/DynamoDB, GCS; `internal/state/lock_status.go`). Commands that change state call `lockState` (`internal/cli/lock.go`), which retries for `--lock-timeout` (else `PICKLR_LOCK_TIMEOUT`, `resolveLockTimeout` in root's `PersistentPreRunE`) and returns the release function; it warns once (`warnUnlocked`, via `state.UnlockedReason`, which looks through wrappers' `Unwrap`) when the backend has no locking configured (S3 without `useLockfile`/`dynamodbTable`, HTTP without `lockAddress`); defer that, never `Backend.Unlock` directly, because with `--lock=false` nothing is taken and a lock another process holds must be left alone.

## External properties

`-D` and `--prop-file` are persistent root flags, and `PICKLR_PROP_<key>` environment variables sit below them; `loadExternalProps` (`internal/cli/props.go`, run in root's `PersistentPreRunE`) merges them into `externalProps`, which every `LoadConfig` call passes. Subcommands must not define their own `PersistentPreRun`, or it replaces root's.

## Required version

Config.pkl `requiredVersion` (e.g. `">= 0.39.0, < 1.0.0"`) is checked in `Evaluator.LoadConfig` against `eval.PicklrVersion` (set from `cli.resolvedVersion` in root's `init`; `internal/eval/required_version.go`). Failures wrap `eval.ErrUnsupportedVersion`, which `backendSettings` returns instead of falling back, so state commands refuse too. Development builds and Go pseudo-versions skip the check.

## Schemas at runtime

`pkg/schemas/embed.go` embeds every schema; the evaluator serves them under the `picklr:` scheme (`amends "picklr:/Config.pkl"`, `import "picklr:/aws/S3.pkl"`). State files amend `picklr:/State.pkl`. In-repo examples still use relative paths or their `PklProject` dependency so the plain `pkl` CLI can evaluate them too. The `pkl` CLI must be on `PATH` (pkl-go shells out to it).

## Testing end to end

`test/e2e` builds the binary and runs init → plan → apply → plan (no changes) → taint → destroy against the null provider, checks validation errors, and plans every example. It exits early (passing) when `pkl` is not installed. `docker_test.go` needs a Docker daemon; `aws_test.go` runs only when `PICKLR_TEST_AWS_ENDPOINT` points at an AWS emulator (CI runs moto as a service: `docker run -p 5000:5000 motoserver/moto`). `remote_state_test.go` covers the S3 and HTTP backends, and the GCS backend when `PICKLR_TEST_GCS_ENDPOINT` points at fake-gcs-server (`docker run -p 4443:4443 fsouza/fake-gcs-server -scheme http -port 4443`, started in CI). `aws_examples_test.go` applies, re-plans and destroys every `examples/aws-*` there too, copying non-Pkl files (e.g. Lambda zips) into the working directory. Both set `PICKLR_STRICT_DECODE=1`, which makes the AWS provider reject desired-config keys its Go structs don't know: json tags must match the snake_case keys the PKL `properties` emit. Examples must reference other resources with `ptr://` (not literal names or mock IDs) so dependencies order creates and deletes. CI (`.github/workflows/ci.yml`) installs pkl, so it always runs there.

## Releasing

Push a `vX.Y.Z` tag (or dispatch the Release workflow with an existing tag); `.github/workflows/release.yml` packages `pkg/schemas` as a Pkl package (`PICKLR_VERSION` env drives `PklProject`'s version/URIs), then runs GoReleaser (`.goreleaser.yaml`) and publishes binaries. The version is injected into `internal/cli.Version`.

## Known Limitations and TODOs

- PKL evaluation requires the external `pkl` CLI on `PATH`
- AWS `Read` (`providers/aws/read.go`) checks that resources still exist (`existenceChecks`, grouped by service in `read*.go`; `HasExistenceCheck` lets `aws_examples_test.go` verify every example resource is reported DELETED after the emulator is reset) and, for types in `inputReaders` (`providers/aws/drift.go`), returns `new_inputs_json`: the recorded inputs with live values for the attributes it can read. Readers only read attributes the type's `inPlaceUpdater` can change. Recorded inputs keep `ptr://` references unresolved, so readers skip attributes holding one (`hasReference`). `readResources` (`internal/cli/refresh_read.go`) reads resources concurrently, at most `refreshParallelism` (refresh/plan `--parallelism`; apply's own) at once, results in state order, for both `refreshAll` and `refreshStateInPlace`; read failures fail the command (`refreshResult.failed`/`readFailure` after refresh writes what it read; `refreshStateInPlace` and `refreshOnlyPlan` return an error before planning); `refreshAll` also records a `refreshEntry` per read for `refresh --json` (`refreshJSON`); `refreshResource` (`internal/cli/helpers.go`) drops missing resources from state and stores drifted inputs, so the next plan is an in-place update that restores the configuration. Other attributes and resource types aren't checked for drift
- AWS resources without dedicated `plan<Resource>` logic plan by attribute (`providers/aws/update.go`): an UPDATE when every changed attribute is listed in `inPlaceUpdaters` for that type, otherwise a REPLACE naming the attributes that force it. Updaters exist for S3 buckets (ACL, versioning, tags, force_destroy), SNS topics, SQS queues, IAM roles, Lambda functions (configuration, environment, layers, tags, and code via `code_sha256`; the Pkl field is `timeoutSeconds` because a `timeout` property on any resource is decoded into `ir.Resource.Timeout`, the apply timeout), DynamoDB tables (billing, capacity, TTL, point-in-time recovery, deletion protection, tags), log groups, CloudWatch alarms and dashboards (`cloudwatch_update.go`), RDS instances (class, storage, password, backups, Multi-AZ, deletion protection, public access, tags), Route53 record TTL, values and alias (the same UPSERT as create), ELBv2 listener port, protocol and default actions, target group health checks (`dns_lb_update.go`), SSM parameter value and settings, Secrets Manager secret description/KMS key and secret version values (`ssm_secrets_update.go`), EC2 instance type (stop, resize, start; `instance_update.go`), RDS DB parameter group parameters (ModifyDBParameterGroup in batches of 20; removed parameters are reset) and DB subnet group description and subnets (ModifyDBSubnetGroup; `rds_groups_update.go`), VPC DNS support and hostnames (ModifyVpcAttribute) and network ACL entries (matched by rule number against the live ACL, then created, replaced or deleted; `vpc_network_acl_update.go`), route table routes (matched by destination against the live table; state records the resolved routes so `ptr://` gateways can be checked for drift; `route_table_update.go`), transit gateway description and options (ModifyTransitGateway; `transit_gateway_update.go`), EKS node group scaling and labels (UpdateNodegroupConfig once ACTIVE; `eks_nodegroup_update.go`), EKS cluster endpoint access and control plane logging (`enabledLogTypes`; UpdateClusterConfig once ACTIVE; new subnets or security groups replace, via `forces`; `eks_cluster_update.go`), CodePipeline role, artifact store and stages (UpdatePipeline with the live version; `codepipeline_update.go`), VPC peering DNS resolution options (ModifyVpcPeeringConnectionOptions, also after accepting on create) and IAM user path (UpdateUser; `peering_user_update.go`), ECS cluster Container Insights (UpdateCluster) and capacity providers and default strategy (PutClusterCapacityProviders; `ecs_cluster_update.go`), transit gateway VPC attachment subnets and DNS/IPv6/appliance mode options (ModifyTransitGatewayVpcAttachment against the live attachment; state records the applied subnets; `tgw_attachment_update.go`), AppConfig application description and configuration profile description and retrieval role (removing the role replaces, via `forces`; `appconfig_update.go`), IAM instance profile role (removed and added; state records the applied role; `instance_profile_update.go`), EFS mount target security groups (ModifyMountTargetSecurityGroups; removing them all replaces, via `forces`; state records the applied groups; `efs_mount_target_update.go`), internet gateway and VPN gateway VPC (detached and re-attached, waiting for a VPN gateway to finish detaching; destroy detaches a VPN gateway first; `gateway_move_update.go`), service-linked role description (UpdateRoleDescription; `service_linked_role_update.go`), ElastiCache replication group description, node type, engine version, failover, Multi-AZ, snapshot settings, parameter group and security groups (ModifyReplicationGroup, applied immediately; `elasticache_update.go`), IAM policy attachment members (attached and detached against the live entities, exclusively; `policy_attachment_update.go`), Elastic IP association (AssociateAddress with reassociation; destroy disassociates first; `eip_update.go`), REST API description (UpdateRestApi), hosted zone comment (UpdateHostedZoneComment) and Glue database description and location (UpdateDatabase; `api_zone_glue_update.go`), EC2 launch templates (a new default version) and VPC endpoint policy, route tables, subnets and security groups (ModifyVpcEndpoint against the live endpoint; `launch_template_endpoint_update.go`), EventBridge target ARN and input (the same PutTargets as create; a new ID replaces, via `forces`; `event_target_update.go`), ELBv2 listener rule conditions, actions (ModifyRule) and priority (SetRulePriorities; `listener_rule_update.go`), ELBv2 load balancer subnets, security groups, idle timeout and deletion protection (`load_balancer_update.go`), S3 bucket policies, lifecycle rules and notifications (the same Put as create; `s3_subresources_update.go`), KMS alias target (UpdateAlias; state records the applied key so a `ptr://` target can be checked for drift) and Secrets Manager secret policies (the same PutResourcePolicy as create; `alias_policy_update.go`), Route53 health check endpoint and failure threshold (UpdateHealthCheck; removing the IP address or port replaces, via `forces`; `health_check_update.go`), RDS (Aurora) cluster backup retention and windows, deletion protection and master password (ModifyDBCluster; `rds_cluster_update.go`), CloudTrail trail settings (UpdateTrail) and logging (`enableLogging`, started on create; `cloudtrail_update.go`), WAF web ACL description, default action, rules and visibility settings (UpdateWebACL with a freshly read lock token; delete reads one too; `waf_update.go`), WAF rule group description and visibility settings (UpdateRuleGroup, sending the live rules back), WAF IP set addresses and description (UpdateIPSet; IP set and rule group deletes read a fresh lock token too), EFS lifecycle policies (PutLifecycleConfiguration, also on create once the file system is available; `efs_update.go`), Redshift cluster node type, count, cluster type and master password (ModifyCluster after waiting for available; `redshift_update.go`), HTTP/WebSocket API name, description, CORS and default endpoint (`apigatewayv2_update.go`; removed CORS is deleted), HTTP API route key, target (`integrationId` sets `integrations/<id>`; state records the applied target), authorization and operation name (UpdateRoute) and integration URI, method, connection, payload format and timeout (UpdateIntegration; `apigatewayv2_routes_update.go`), Cognito user pool password policy, sign-up, verified attributes, MFA and email settings, app client OAuth settings, URLs, auth flows and token validity, and identity pool name, unauthenticated access and providers (`cognito_update.go`: the Update calls reset omitted settings, so each starts from the live resource), OpenSearch domain cluster config and EBS options (configured keys laid over the live settings; `opensearch_update.go`), SNS subscription filter policy and scope, raw delivery and redrive policy (`subscription_update.go`; Subscribe returns the real ARN even while confirmation is pending), CloudFront distribution enabled flag, price class, origins and cache behaviors (UpdateDistribution with the current ETag; destroy disables and waits when CloudFront refuses to delete an enabled distribution; `cloudfront_update.go`), EBS volume size (grow only: a shrink forces a replacement through the updater's `forces` hook) and type, and subnet public IP mapping (`volume_subnet_update.go`), Kinesis stream capacity mode, shard count and retention (waiting for ACTIVE between changes; `kinesis_update.go`), EventBridge rule schedule, pattern, description and state (the same PutRule as create) and Step Functions definitions and roles (`rules_workflows_update.go`), ECR repository tag mutability, scan on push, lifecycle policy and tags (`ecr_update.go`), IAM managed policy documents (a new default version, pruning the oldest at IAM's five-version limit) and KMS key description, policy, enabled state and rotation (`policy_kms_update.go`), security group ingress/egress rules (`security_group.go`: only changed rules are authorized or revoked; unset egress means the AWS allow-all default), Auto Scaling group sizes, launch template and subnets, and ECS service desired count, task definition and network (`providers/aws/scaling.go`), and tags on EC2 resources (`ec2TagUpdater`, combined with a settings updater via `withTags` where one exists). Tag-only updaters and drift readers for other services are declared as `tagger`s in `providers/aws/tags_data.go` and `tags_edge.go` (every AWS type with `tags` now has an updater) (`registerTaggers` in `tags.go` adds both; a type that also has a settings updater, like SSM parameters, gets both via `withTags`/`mergeReaders`); ARNs not recorded in state are built with the account ID from STS. `test/e2e/aws_tags_test.go` checks a tag change updates every tagged resource in place
- Docker provider settings (`host`, `certPath`, `apiVersion` in Docker.pkl's Config; `dockerSettings` in Config.pkl emits `providers["docker"]` only when one is set) are applied by `Configure` (`settings`, `clientOptions`: environment first, then the settings); `registryAuth` becomes flat `registryUsername:<host>`/`registryPassword:<host>` settings, sent with pulls by `registryAuth` (`providers/docker/registry_auth.go`, `imageRegistry`), and `maskedProviderSettings` (`internal/cli/sensitive.go`) masks them and AWS `secretKey` in plan and state output; Docker `providerAliases` emit `providers["docker.<alias>"]` with unset settings inherited
- Docker image builds and pulls read the daemon's JSON stream with `readStream` (`providers/docker/stream.go`), which fails on the error reported in it, with the last lines of build output; `docker_image` takes `buildArgs`, `labels`, `target`, `platform`, build options `noCache`/`pull`/`cacheFrom`/`network`/`extraHosts`/`shmSize` (in place; `force` builds with noCache and pull, `buildHosts`), and state records `context_hash` (`contextHash` in `providers/docker/build_context.go`, honouring `.dockerignore`): the provider implements `provider.AlwaysPlanner` (`internal/provider/always_plan.go`), so the engine plans unchanged images and a changed context replaces them, shown as a `noop` diff entry with `ForcesReplacement`; `keepLocally` (in state as `keep_locally`) leaves the image on destroy; pulled images record `repo_digest` and `keepUpdated` (`tagMoved`, `providers/docker/image_updates.go`: DistributionInspect at plan, adding `name` to the changes) re-pulls a moved tag; `docker_tag` (`tags` block, keyed by the new name; `providers/docker/tag.go`: state `source_image_id`, Plan re-tags when the source names another image (AlwaysPlan), Read reports a removed or moved tag missing; Docker.pkl adds dependsOn and replaceTriggeredBy on a declared source image); `attach` runs a container once (`runToExit`, `providers/docker/container_run.go`: waits within `waitTimeout`, fails on a non-zero exit, records `exit_code` and with `logs` `container_logs`; not stopped drift); containers take `uploads` (copied in with CopyToContainer before start, `providers/docker/container_uploads.go`; a change replaces); images and containers take `triggers` (a string map the provider ignores, so a change replaces them); `tags` (state `tags`, applied by `retag` in `providers/docker/image_tags.go`) and `push` (`pushImage`, recording `repo_digest`; an UPDATE pushes what wasn't pushed yet) are the other `imageInPlace` attributes: an UPDATE retags, pushes and rewrites state
- Started containers are checked by `checkRunning` (`mustRun`, default true) or, with `wait`, `waitHealthy` (`providers/docker/container_wait.go`, `waitTimeout`); a failure removes the container (`removeFailed`) and reports the exit code and log tail (`exitedError`). `wait`/`waitTimeout`/`mustRun` are emitted only when not the default and update in place; `liveContainer` reports `running`, and `mergeLive` records `running = false` for a stopped container unless `mustRun = false`, so the next plan replaces it
- Docker `Read` (`providers/docker/provider.go`, `drift.go`) reports deleted resources and returns live container, network and volume attributes as `new_inputs_json` (network `attachable` and driver `options` too; image `tags` against the image's `RepoTags`, and `retag` re-tags every wanted tag so a removed or moved one comes back; network `ipam` ranges are matched by subnet, keeping only the configured keys: `matchIPAM`, `providers/docker/network_ipam.go`, which also validates them for `NetworkCreate`; `enableIpv6`). Container `publish` entries (`providers/docker/container_publish.go`: `publishPorts`, `livePublish`, `matchPublish`) add protocol, host IP and daemon-picked host ports, recorded in state as `published_ports`; `ports` drift compares only its own host ports (`subset`). Containers join every listed network (`firstNetwork`, `connectNetworks`, `providers/docker/container_networks.go`) with `networkAliases`; volumes take `driverOpts` and `labels`. `mergeLive` skips recorded values holding a `ptr://` reference (`hasReference`). Container `capAdd`/`capDrop` (compared by `matchCapabilities`, ignoring case and `CAP_`), `privileged`, `readOnly` and `securityOpt` go into the HostConfig, and `mounts` (`providers/docker/container_mounts.go`: `containerMounts`, `matchMounts` by target, relative bind sources resolved by `hostPath`) into its Mounts; `entrypoint`, `hostname`, `domainname`, `dns`, `dnsSearch`, `dnsOptions` and `extraHosts` (`applyDNS`, `matchAddresses`, `providers/docker/container_dns.go`) too, as do `ulimits`, `shmSize`, `devices` (`matchDevices`) and `sysctls` (`providers/docker/container_limits.go`). `stopSignal` (compared by `sameSignal`), `stopTimeout` and `init` too. `groupAdd`, `tty` and `stdinOpen` too. `pullPolicy` (`missing` default, `always`, `never`; in place) decides when apply pulls. `gpus` become DeviceRequests (`deviceRequests`/`liveGpus`, `providers/docker/container_gpus.go`; Compose `gpus` and `deploy.resources.reservations.devices`); a container that fails to start is removed too. So is `platform` (`providers/docker/container_platform.go`: pulled for that platform when the local image differs, created with it; Read inspects the container's image only when inputs record one, `matchPlatform`; Compose `deploy.restart_policy` maps to `restart`, `restartPolicy`). So are `oomScoreAdj`, `oomKillDisable`, `memorySwappiness`, `pidMode`, `ipcMode`, `usernsMode`, `utsMode`, `tmpfs` (path to options; Compose `tmpfs`, `tmpfs` in `internal/compose/settings.go`), `links` (alias to container name; `containerLinks`/`liveLinks`, `providers/docker/container_links.go`; Compose `links` add a dependency), `cgroupnsMode`, `deviceCgroupRules`, `annotations`, `postStart`/`preStop` hooks (`runHook`/`runPreStop`, `providers/docker/container_hooks.go`; exec; preStop recorded in state as `pre_stop` because delete has only the prior state; hooks change in place; Compose `label_file` via `serviceLabels`), `cgroupParent`, `runtime` and `volumesFrom` (Compose `volumes_from`, `volumesFrom` in `internal/compose/settings.go`) (`resolveContainerModes` reads `container:` network, PID and IPC modes back as names; Compose `service:` modes add a dependency). The `healthcheck` (with `startInterval`, and `disable` for test `NONE`; `liveHealthcheck`/`matchHealthcheck`, `providers/docker/container_healthcheck.go`, durations compared parsed) too. So are `volumes`, `secrets` and `logging` (`containerBind`/`secretBind` build the binds for create and drift; `matchVolumes`, `matchSecrets`, `matchLogging` in `providers/docker/container_binds.go`). So are `networkMode` (a `container:` mode's ID is read back as the name, `resolveContainerModes`) and first-network `ipv4Address`/`macAddress` (`firstNetwork`; `liveAddresses`/`matchOne` accept an address on any network). A container's `restart` policy and `memory`/`cpus`/`memoryReservation`/`memorySwap`/`pidsLimit`/`cpuShares`/`cpusetCpus`/`cpuPeriod`/`cpuQuota`/`blkioWeight` limits update in place (per-device `blkioWeightDevice`/`blkioDevice{Read,Write}{Bps,Iops}`, the embedded `blkioDevices` in `providers/docker/container_blkio.go`, are set only on create and replace; an empty live value isn't drift) (a live `blkioWeight` of 0, discarded by a kernel without IO weights, isn't drift) (`containerInPlace`, `ContainerUpdate`; removing a limit replaces, see `removedLimits`); any other change plans a replacement
