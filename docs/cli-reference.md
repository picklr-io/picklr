# CLI Reference

Picklr provides a set of commands to manage infrastructure lifecycle. All commands accept an optional path argument pointing to a directory or `.pkl` file; the default is `main.pkl` in the current working directory.

## Global Flags

| Flag | Description |
|------|-------------|
| `--target <address>` | Target specific resources (repeatable). A target is an exact address, a resource type (`aws:S3.Bucket` targets every bucket) or a glob pattern (`'null_resource.web-*'`, `'aws:EC2.*'`; quote it for the shell), matched against the configuration and state. A target that matches nothing is an error. `refresh`, `--refresh` and `--refresh-only` read only the targeted resources in state and what they depend on (data sources are always read again). Dependencies are included automatically; when a target is destroyed (`destroy`, or removed from the configuration), the resources in state that depend on it are destroyed with it, first. A targeted destroy leaves the rest of state alone, outputs and data source reads included (an output that named a destroyed resource keeps its value until the next apply). |
| `-D key=value` | Set an external property, read in Pkl with `read("prop:key")` (repeatable). Every command that evaluates the configuration takes it, including `validate`, `graph`, `import`, `console`, and `destroy`, `refresh` and `state` commands, which evaluate `main.pkl` for its backend. |
| `--prop-file <path>` | Read external properties from a file: `key=value` lines (blank lines and `#` comments skipped) or a JSON object (non-string values are passed as JSON). Repeatable; later files win, and `-D` wins over files. `PICKLR_PROP_<key>` environment variables set properties below both. |
| `--lock=false` | Don't take the state lock (and don't release one another process holds) on commands that change state: apply, destroy, import, refresh, taint/untaint, `state mv`/`rm`/`push`/`migrate`, `migrate-from-terraform` and `workspace delete`. A warning is printed. Use it only when nothing else can change the state, e.g. a backend whose lock can't be written. Not with `--lock-timeout`. |
| `--lock-timeout <duration>` | Wait this long (e.g. `2m`) for a state lock held by another process instead of failing at once. Default `0`; `PICKLR_LOCK_TIMEOUT` sets it below the flag. |
| `--backups <n>` | How many backups of each workspace's state to keep, or `off` (`0`) for none. Default 10; `PICKLR_STATE_BACKUPS` sets it below the flag. See [State Backups](state-management.md#state-backups). |
| `--chdir <dir>` | Switch to this directory before running the command, as if picklr were started there: `picklr --chdir infra/prod plan` finds `infra/prod/main.pkl` and `infra/prod/.picklr`, and relative paths in other arguments (`-o plan.json`, `--prop-file`, a saved plan) resolve there too. |
| `--no-color` | Print no ANSI colors. Color is also off when `NO_COLOR` is set to anything non-empty ([no-color.org](https://no-color.org)) and when standard output isn't a terminal (piped or redirected); `FORCE_COLOR` turns it back on for the latter, e.g. for CI logs that render colors. `--no-color` and `NO_COLOR` win over `FORCE_COLOR`. |
| `--log-level <level>` | `debug`, `info` (default), `warn` or `error`; logs go to stderr. `debug` logs every provider call (RPC, resource type and name, the action a plan chose, whether a read found the resource, duration), state reads and writes with their serial, the state lock being taken and released, and every AWS API call (service, operation, HTTP status, duration, request ID, attempts when retried; never request or response bodies). Retries after transient errors are logged at `warn`. An unknown level is an error. `PICKLR_LOG_LEVEL` sets the level when the flag isn't given. |
| `--log-file <path>` | Append logs to this file as JSON lines (one object per entry: `time`, `level`, `msg` and its attributes) instead of writing them to stderr; parent directories are created and a relative path resolves after `--chdir`. `PICKLR_LOG_FILE` sets it when the flag isn't given. Useful for keeping debug logs as a CI artifact. |

## Commands

### `picklr init`

Initialize a new Picklr project.

```bash
picklr init
```

Creates:
- `.picklr/` directory
- `.picklr/state.pkl` with a generated lineage UUID
- `.picklr/.gitignore`, so git skips state backups, installed plugins, the audit log and lock files (state and `providers.lock` can still be committed)
- `main.pkl` configuration template

Existing files are left as they are.

When an existing `main.pkl` declares `requiredProviders`, `init` also installs those plugins, as `picklr providers install` does.

### `picklr validate [path]`

Validate the configuration without state or credentials: Pkl syntax and types, that every provider it uses exists, that resource and data source addresses are unique, and that dependencies resolve without a cycle.

```bash
picklr validate
picklr validate ./environments/prod/
picklr validate ./main.pkl
picklr validate --json      # {"valid": ..., "resources": N, "data_sources": N, "outputs": N, "error": "..."}; exits 1 when invalid
```

### `picklr plan [path]`

Generate an execution plan comparing desired configuration with current state.

```bash
picklr plan
picklr plan --refresh          # Refresh state from providers before planning
picklr plan --json             # Output plan as JSON
picklr plan --markdown > plan.md   # Output plan as Markdown for a pull request comment
picklr plan --target aws:S3.Bucket.logs
picklr plan --refresh --detailed-exitcode   # In CI: exit 2 on changes or drift
picklr plan --destroy -o destroy.json       # Review a destroy, then: picklr apply destroy.json
picklr plan --replace aws:EC2.Instance.web  # Plan replacing a resource that hasn't changed
```

| Flag | Description |
|------|-------------|
| `--refresh` | Refresh resource state from providers before planning (drift detection) |
| `--parallelism <n>` | Read at most n resources at once when refreshing (`--refresh`, `--refresh-only`; default 10) |
| `--json` | Output the plan in JSON format |
| `--markdown` | Output the plan as GitHub-flavoured Markdown for a pull request comment: a heading and summary table, each change in a collapsible section with its attribute diff, output changes, and sensitive values masked. A plan too long for a comment (GitHub allows 65,536 characters) is cut to one line per change, then to the first changes and a count of the rest. Can't be combined with `--json` |
| `-o, --out <file>` | Save the plan to apply later with `picklr apply <file>` (also with `--json`) |
| `--replace <address>` | Plan a replacement of the resource even though its configuration is unchanged (repeatable; an address, a resource type or a glob pattern such as `aws:EC2.Instance.web-*`, each matching at least one resource in the configuration). Resources referencing it are planned again, as for any replacement. Unlike `picklr taint`, nothing is written to state |
| `--detailed-exitcode` | Exit 0 when there are no changes, 1 on an error and 2 when the plan has changes |
| `--refresh-only` | Read every resource and data source and show what changed outside Picklr, planning no resource changes. Applying the plan (saved with `-o`, or `apply --refresh-only`) records what was found in state. Exit code 2 with `--detailed-exitcode` when something changed |
| `--destroy` | Plan destroying every resource in state, or the `--target` resources and what depends on them. Save it with `-o` and run it later with `picklr apply <file>` |

### `picklr apply [path]`

Apply configuration changes to infrastructure.

```bash
picklr apply
picklr apply --auto-approve
picklr apply --on-error continue
picklr apply saved-plan.json    # Apply a previously saved plan (no prompt)
```

A saved plan was reviewed when it was made (`picklr show saved-plan.json` shows it again), so applying it doesn't ask for confirmation. Apply refuses a saved plan once state has changed since it was made.

| Flag | Description |
|------|-------------|
| `--auto-approve` | Skip interactive confirmation (needed with `--json`, unless applying a saved plan) |
| `--refresh` | Refresh state before applying |
| `--refresh-only` | Show what changed outside Picklr and, once confirmed, record it in state without changing any resource (a reviewed `picklr refresh`) |
| `--json` | Output results in JSON format |
| `--json-events` | Stream progress as JSON lines (see [JSON events](#json-events); needs `--auto-approve` like `--json`, not with `--json`) |
| `--on-error <mode>` | Error handling: `fail` (default, stop on first error) or `continue` (apply remaining resources) |
| `--parallelism <n>` | Run at most n resource operations at once (default 10; `1` runs them one at a time) |
| `--replace <address>` | Replace the resource even though its configuration is unchanged (repeatable; addresses, types or patterns as for `plan`; not with a saved plan, where `plan --replace` does it) |

Only `y` or `yes` approves. Any other answer stops with "apply cancelled" and exit code 1, and so does standard input closing before an answer (e.g. in CI without `--auto-approve`), with a message naming `--auto-approve`. The same holds for `destroy` and `force-unlock`.

When `--on-error continue` is set, Picklr will attempt to apply all independent resources even if some fail. Resources that depend on a failed resource are automatically skipped. The partial state is always saved.

Apply and destroy save the state after each change they complete, not only at the end, so even a process that is killed outright (a lost CI runner, an out-of-memory kill) loses only the changes that were in progress. The lock it held is cleared by the next command, since its holder has exited (with a remote backend, use `picklr force-unlock`).

Ctrl-C, or SIGTERM as CI sends when it cancels a job, stops any command at once while nothing is being changed: planning, refreshing, importing, or waiting for the lock (another process's lock is left alone). While `apply` or `destroy` is making changes, it stops gracefully instead: no further change starts, the ones in progress finish, the changes made so far are written to state, the lock is released, and Picklr exits with code 1 saying the run was interrupted. Run the command again to make the rest. A second Ctrl-C cancels the changes in progress too, so their results may not be recorded in state; a third ends the process at once.

### `picklr destroy`

Destroy all managed resources.

```bash
picklr destroy
picklr destroy --auto-approve
picklr destroy --on-error continue
```

| Flag | Description |
|------|-------------|
| `--auto-approve` | Skip interactive confirmation (needed with `--json`) |
| `--json` | Output results in JSON format |
| `--json-events` | Stream progress as JSON lines (see [JSON events](#json-events)) |
| `--on-error <mode>` | Error handling: `fail` (default) or `continue` |
| `--parallelism <n>` | Run at most n deletions at once (default 10) |

### `picklr refresh`

Read every resource and data source in state from its provider and record what changed outside Picklr: deleted resources leave state (the next plan recreates them), drifted attributes are recorded (the next plan restores the configuration) and data sources are read again.

```bash
picklr refresh
picklr refresh --target 'aws:EC2.Instance.web-*'   # Only these and what they depend on
picklr refresh --parallelism 20                    # Read up to 20 resources at once
```

| Flag | Description |
|------|-------------|
| `--parallelism <n>` | Read at most n resources at once (default 10). Results print in state order. `plan --refresh` and `--refresh-only` take the same flag; `apply` uses its own `--parallelism` |
| `--json` | Print one JSON object instead of the report: `resources` and `data_sources`, each entry with `address`, `status` (`ok`, `drifted`, `deleted` or `error` for resources; `ok`, `changed` or `error` for data sources), drifted `attributes` (`name`, `recorded`, `live`; sensitive values masked) and `error`; and the counts `drifted`, `deleted`, `data_changed`, `failed` and `state_written`. Read failures still exit 1, after the JSON |

`plan --refresh-only` shows the same report without writing state.

A resource or data source that can't be read (e.g. access denied) prints `ERROR`. `refresh` still records what it could read and then exits 1, naming the failures; `plan --refresh`, `apply --refresh` and `--refresh-only` stop before planning, since planning would use stale state.

### `picklr check [path]`

Test the configuration's [checks](configuration.md#checks) against the current state, without planning or changing anything: for a scheduled monitoring job, or to confirm the infrastructure still looks right.

```bash
picklr check                 # Checks against state as recorded
picklr check --refresh       # Read every resource first (state isn't written)
picklr check --json          # A JSON array of results
```

| Flag | Description |
|------|-------------|
| `--refresh` | Read every resource from its provider first, so the checks see the infrastructure as it is now. Nothing is written |
| `--parallelism <n>` | With `--refresh`, read at most n resources at once (default 10) |
| `--json` | Print the results as an array: `name`, `status` (`pass`, `fail` or `unknown`), `value` (left out for sensitive attributes) and `message` |

It exits 1 when any check fails or can't be tested, for example because it refers to a resource that isn't in state (or, with `--refresh`, was deleted). It takes no lock.

### `picklr test [path...]`

Run the configuration's tests: test files amending `picklr:/Test.pkl`, by default every `.pkl` file in `tests/`. Each run plans the configuration (by default `../main.pkl` from the test file) with its own external properties, and compares the planned actions, output values and check results with what it expects. A run with `command = "apply"` also applies the plan, and can check resources' `attributes` afterwards. A file's runs share a throwaway state, empty at first, so a run after an apply plans against what it made; whatever they applied is destroyed when the file ends, even after a failure (a failed destroy is reported as a `(destroy)` failure naming what was left). The configuration's own state is never read or written.

```pkl
// tests/plan.pkl
amends "picklr:/Test.pkl"

runs {
  new {
    name = "staging gets three app servers"
    props { ["env"] = "staging"; ["replicas"] = "3" }
    expect {
      actions { ["null_resource.app-3"] = "CREATE" }
      outputs { ["env"] = "staging" }
      checks { ["not-prod"] = "pass" }
    }
  }
  new {
    name = "replicas must be a number"
    props { ["replicas"] = "many" }
    expectError = "many"
  }
  new {
    name = "applies, then has nothing left to do"
    command = "apply"
    expect { attributes { ["null_resource.db"] { ["id"] = "null-db" } } }
  }
  new {
    name = "no changes after apply"
    expect { actions { ["null_resource.db"] = "NOOP" } }
  }
}
```

```bash
picklr test                  # Every file in tests/
picklr test tests/plan.pkl   # One file
picklr test --filter staging # Only runs whose name contains "staging"
picklr test --json           # passed, failed and runs (file, run, command, passed, failures)
```

`actions` takes `CREATE`, `UPDATE`, `REPLACE`, `DELETE`, `READ` or `NOOP`; an output not known until apply is `"(known after apply)"`. Properties given with `-D` apply to every run, under each run's own `props`. It exits 1 when any expectation fails, listing each one. See [Testing configurations](testing.md).

### `picklr fmt [path]`

Format PKL configuration files.

```bash
picklr fmt
picklr fmt --check             # Check formatting without writing
picklr fmt --check --diff      # ...and show what would change, as a unified diff
picklr fmt ./environments/
```

| Flag | Description |
|------|-------------|
| `--check` | Verify formatting without modifying files (exit code 1 if unformatted) |
| `--diff` | Print a unified diff of each change (trailing whitespace is marked `⏎`) |
| `--write` | Write formatted output (default: true) |

Directories whose names start with `.` (such as `.picklr`, where state lives, and `.git`) are skipped.

### `picklr graph [path]`

Print the dependency graph of the configuration's resources and data sources (references, `dependsOn` and `replaceTriggeredBy`).

```bash
picklr graph | dot -Tpng > graph.png   # Graphviz DOT (the default)
picklr graph --json                    # {"nodes": [...], "edges": [...], "order": [...]}
```

With `--json`, each node has `address`, `type`, `name`, `provider` and `mode` (`resource` or `data`); each edge goes `from` a dependent `to` what it depends on, with `kind` `reference`, `dependsOn` or `replaceTriggeredBy`; `order` is the creation order (destroy runs it backwards). `count`/`forEach` resources appear expanded.

### `picklr providers [path]`

List the providers the configuration uses or state records. For each it shows the names of its settings (never their values, which can hold credentials) and the resource and data source types it manages, counted in the configuration and in state:

```
aws
  settings: profile, region
  configuration: aws:EC2.Vpc (1), aws:S3.Bucket (2)
  state: aws:S3.Bucket (2)
```

A provider listed only under state still has resources to destroy. Each provider is compiled in, served by a plugin (`(plugin: <path>)`, see [Provider Plugins](providers.md#provider-plugins)), or marked `(not available: ...)` when it is neither, e.g. one recorded by a build with a provider this one doesn't have. With no configuration it lists what state records.

| Flag | Description |
|------|-------------|
| `--json` | Print `{"providers": [{"name", "builtin", "source" ("builtin", "plugin" or "missing"), "plugin" (the plugin's path), "settings", "config": {"resources", "data"}, "state": {"resources", "data"}}]}` |

`picklr providers install [provider...]` downloads the plugins `main.pkl` names in `requiredProviders` into `.picklr/plugins`, checks each download against its configured SHA-256 for this platform (printing the checksum to add when there is none), and records the executable in `.picklr/providers.lock`. Installed plugins are kept and checked against the lock; `--upgrade` downloads them again. `--json` prints what it did. See [Required providers](providers.md#required-providers).

`picklr providers lock [provider...]` records the SHA-256 of provider plugins in `.picklr/providers.lock` (every plugin the configuration and state use, or the named ones). Picklr records a plugin on first use and refuses one whose checksum no longer matches; see [Plugin checksums](providers.md#plugin-checksums). `PICKLR_PLUGIN_LOCK=off` skips the check. `PICKLR_REATTACH_PROVIDERS` connects to plugins already running under a debugger; see [Debugging a plugin](providers.md#debugging-a-plugin).

`picklr providers schema <provider>` prints the Pkl schema a provider plugin serves (what `import "picklr:/plugins/<provider>.pkl"` loads). For a compiled-in provider it lists the schema modules under `picklr:/<provider>/`, and `--module S3` prints one of them.

### `picklr console`

Launch an interactive REPL for inspecting state and configuration.

```bash
picklr console
```

Available console commands:

| Command | Description |
|---------|-------------|
| `state` | Show full state |
| `state.resources` | List resources in state |
| `state.data` | List data sources in state |
| `state.outputs` | Show state outputs |
| `resource <address>` | Show details of a specific resource or data source |
| `data <address>` | Show what a data source read |
| `output <name>` | Show a specific output value |
| `config` | Show loaded configuration |
| `config.resources` | List configured resources |
| `config.data` | List configured data sources |
| `json <state\|state.resources\|state.data\|state.outputs>` | Output part of the state as JSON |
| `help` | Show available commands |
| `exit` | Exit the console |

### `picklr state <subcommand>`

Inspect and change state in the configured backend.

```bash
picklr state list                 # Resources in state, then data sources read
picklr state show <address>       # One resource's (or data source's) inputs and outputs
picklr state list --json          # Addresses, types, names and providers as JSON
picklr state list 'null_resource.web-*' aws:S3.Bucket  # Only addresses an exact address, type or glob pattern selects
picklr state list --id vpc-0abc   # The resource whose id output is vpc-0abc
picklr state show <address> --json  # One resource as JSON (sensitive values masked); data sources have "mode": "data"
picklr state show 'aws:EC2.Instance.web-*' aws:RDS.Instance  # Several resources by address, type or pattern (an array with --json)
picklr state mv <from> <to>       # Rename a resource's address, keeping the resource; dependents' references follow
picklr state rm <address>...      # Forget resources (does not destroy them) or data source reads; addresses, types or glob patterns, all must match
picklr state mv <from> <to> --dry-run   # Print what would change without writing state (also state rm --dry-run)
picklr state pull > state.pkl     # Print the state
picklr state push state.pkl       # Replace the state with a file (--force for another lineage or older serial)
picklr state migrate              # Copy state to the backend main.pkl now names (--force to overwrite)
picklr state backups              # Backups of the current workspace's state, newest first (--json)
picklr state restore 12           # Make backup 12 the current state, under a new serial (--auto-approve; --force for another lineage)
picklr state rekey                # Re-encrypt state and backups: old key in PICKLR_STATE_ENCRYPTION_KEY_OLD, new in PICKLR_STATE_ENCRYPTION_KEY (--all-workspaces, --decrypt, --auto-approve)
picklr state encryption           # How state and each backup are encrypted, and whether the key opens them (--check, --json, --all-workspaces)
picklr state lock-info            # Whether the state is locked, and by whom (--check exits 1 when locked; --json)
picklr state replace-provider file files  # Record provider "files" instead of "file" (--dry-run, --auto-approve, --json)
```

Every command that writes state first keeps the state it replaces as a backup (see [State Backups](state-management.md#state-backups)). `state restore` changes only state, not infrastructure: run `picklr plan` afterwards to see the difference. The state it replaces is backed up too, so a restore can be undone.

`state replace-provider <from> <to>` changes the provider every resource and data source managed by `<from>` records, and moves the provider settings state keeps for `<from>` (which `destroy`, `refresh` and `import` use) to `<to>`. It refuses when `<to>` already has different settings recorded, or when nothing uses `<from>`. Change the configuration to name the new provider too. It asks first unless `--auto-approve` is given; `--json` needs `--auto-approve` (or `--dry-run`).

### `picklr taint <address>...` / `picklr untaint <address>...`

Mark resources to be destroyed and recreated on the next apply, or remove the mark.

```bash
picklr taint aws:EC2.Instance.web                 # One resource
picklr taint 'aws:EC2.Instance.web-*' aws:RDS.Instance  # Patterns and types; all must match something in state
picklr untaint --dry-run null_resource            # Print what would change without writing state
```

Each argument is an address, a resource type or a glob pattern; if any matches no resource in state, nothing changes. Data sources can't be tainted: every plan reads them again.

`state mv`, `state rm`, `state restore`, `state replace-provider`, `taint` and `untaint` each move the state serial on, so a plan saved before them is refused as stale.

### `picklr show [plan-file]`

Show the current state, or review a plan saved with `plan -o` before applying it.

```bash
picklr show                    # Resources, data sources and outputs in state
picklr show --json             # State as JSON
picklr show plan.json          # The saved plan's changes, as plan printed them
picklr show plan.json --json   # The saved plan as JSON
picklr show plan.json --markdown  # The saved plan as Markdown, as plan --markdown prints it
```

Sensitive values are masked in all of these; the plan file itself keeps them so `apply` can use it.

### `picklr output [name]`

Print the outputs recorded by the last apply.

```bash
picklr output                  # All outputs
picklr output --json           # All outputs as JSON
picklr output db_password      # One value: a string unquoted, a map or list as indented JSON
picklr output ids --json       # One value as compact JSON
URL=$(picklr output url --raw) # A string, number or boolean exactly, with no trailing newline
```

`--raw` needs an output name and refuses maps and lists (use `--json` for those).

Outputs listed in `sensitiveOutputs` print as `(sensitive value)`, except when asked for by name, so scripts can still read them.

### `picklr import <address> <id>`

Bring a resource that already exists under Picklr's management.

```bash
picklr import aws:S3.Bucket.logs my-logs-bucket
picklr import docker_container.web 3f2a9c...
picklr import --dry-run aws:S3.Bucket.logs my-logs-bucket   # Check it exists and print what would be recorded; state is untouched
```

Declare the resource in `main.pkl` first. The ID is the value of the attribute Picklr identifies the resource by: a bucket's name, a queue's URL, a topic's ARN, an EC2 resource's ID. Import looks the resource up with the provider settings from `main.pkl` and fails if it doesn't exist; types Picklr can't look up by a single ID (WAF resources, for example) can't be imported.

An `imports` entry in the configuration does the same through `plan` and `apply`, so the import can be reviewed first (see the configuration guide).

Import records the configured settings, with the live values Picklr can read for drift laid over them, so the next `plan` updates in place whatever differs (a missing tag, say) rather than replacing the resource. Settings Picklr can't read are assumed to match the configuration. Import also records the outputs apply would for the commonly referenced types (ARNs of S3 buckets, IAM roles, users, groups and policies, Lambda functions, SQS queues, Secrets Manager secrets, ELBv2 target groups and load balancers, and KMS key IDs and ARNs). Other types record only the identifying attribute, and `plan` reports a reference to an output they lack.

### `picklr force-unlock <lock-id>`

Release a state lock left behind by a command that was killed. The ID comes from the "state is locked" error. Asks for confirmation unless `--force` is given.

### `picklr workspace <subcommand>`

Manage workspaces for isolated state environments.

```bash
picklr workspace list          # List all workspaces
picklr workspace new staging   # Create a new workspace
picklr workspace select staging # Switch to a workspace
picklr workspace delete staging # Delete a workspace (refuses while it has resources; --force to forget them)
picklr workspace show          # Show current workspace
picklr workspace list --json   # {"workspaces": [...], "current": "staging", "selected_by": "file"}
picklr workspace show --json   # {"name": "staging", "selected_by": "file"}; selected_by is env (PICKLR_WORKSPACE), file (.picklr/workspace) or default
```

Each workspace has its own state (`state.<name>.pkl`, or `<key>.<name>.pkl` in an S3 or GCS bucket) and lineage UUID. The commands list, create and delete workspaces in the configured backend.

Set `PICKLR_WORKSPACE` to select the workspace for every command without changing `.picklr/workspace`, so parallel CI jobs sharing a checkout don't race:

```bash
PICKLR_WORKSPACE=pr-123 picklr apply --auto-approve
```

A workspace it names that doesn't exist yet starts with empty state. While it is set, `workspace select` refuses, `workspace new` creates without switching, and `workspace show` notes `(selected by PICKLR_WORKSPACE)` on stderr.

### `picklr policy-check [plan-file]`

Check a plan against policy rules.

```bash
picklr policy-check plan.json
picklr policy-check --json plan.json   # {"violations": [{"rule", "severity", "address", "message"}], "errors", "warnings", "passed"}
```

It exits 1 when an error-severity rule fails, with or without `--json`.

Policies are defined in a JSON file (`--policy`, default `.picklr/policies.json`) with rules that can:
- Deny specific actions (`deny_action`, with the action in `action` or `value`)
- Require a property to have a value (`property_equals`; an unset property fails) or not to have one (`property_not_equals`)
- Require properties to be set on creates, updates and replacements (`require_property`)

A rule's condition goes in `type` (or `condition`). `property` is a key or a dotted path into nested values (`tags.Name`). A rule with an unknown condition, or without the property or action it needs, is an error rather than being skipped. See [CI/CD](ci-cd.md#policy-file-format) for the file format.

### `picklr audit`

Print the audit log: one line per command that changed state, oldest first, with its time, operation, workspace, user, the serial it wrote, its change counts, failed resources and error.

```bash
picklr audit --last 10
picklr audit --operation apply --operation destroy --since 24h
picklr audit --json
```

| Flag | Description |
|------|-------------|
| `--operation` | Only these operations (`apply`, `destroy`, `state.rm`, ...; repeatable) |
| `--since` | Only entries at or after a time: a duration back from now (`24h`) or an RFC 3339 time |
| `--last` | Only the last N matching entries |
| `--json` | Print the entries as a JSON array (`[]` when none match) |

The log is `.picklr/audit.log`, or the file `PICKLR_AUDIT_LOG` names; with `PICKLR_AUDIT_LOG=off` nothing is logged and `picklr audit` is an error.

### `picklr version`

Print the version and platform. With `--json`, print `version`, `commit` and `modified` (from the Go build's VCS stamp, when present), `go_version`, `platform` and the built-in `providers`, for scripts:

```bash
picklr version --json | jq -r .version
```

### `picklr migrate-from-terraform [tf-dir]`

Migrate from Terraform to Picklr.

```bash
picklr migrate-from-terraform .
picklr migrate-from-terraform --state-file ./terraform.tfstate
```

Reads `terraform.tfstate` in `tf-dir` (default: the current directory), or the file `--state-file` names, and converts it to Picklr state, mapping Terraform resource types to Picklr equivalents. The state is written through the configured backend, in the current workspace, under the state lock, with a serial above the one it replaces.

Resources `main.pkl` configures (at the same address) are recorded with their configured settings, dependencies and lifecycle, as if Picklr had applied them, so the first plan is a no-op instead of a replacement; Terraform's attributes become their outputs. Run `picklr refresh` afterwards to read the live values Picklr checks for drift. Instances keep Terraform's addresses: `count` instances are named `web[0]`, `for_each` ones `each["key"]` (in Pkl, `name = "each[\"\(key)\"]"`). Resources the configuration doesn't have are listed in a warning, because the next plan deletes them. Data sources are skipped.

| Flag | Description |
|------|-------------|
| `--state-file` | Terraform state to read instead of `<tf-dir>/terraform.tfstate` |
| `--force` | Replace the current state even if it already holds resources (by default the command refuses) |
| `--dry-run` | Print each Terraform address, the Picklr address it becomes and whether `main.pkl` configures it, without writing state or taking the lock |
| `--json` | Print the result as JSON: `dry_run`, `state_file`, `workspace`, `serial`, `lineage`, `resources` (`address`, `type`, `provider`, `terraform_address`, `configured`), `unconfigured` and `outputs` |

### `picklr migrate-from-compose [compose-file...]`

Convert a Docker Compose file into a Picklr configuration for the Docker provider.

```bash
picklr migrate-from-compose
picklr migrate-from-compose compose.yaml compose.prod.yaml -o prod/main.pkl
picklr migrate-from-compose --stdout
picklr migrate-from-compose --import
```

Reads the files named, merged in order. Without arguments it reads `COMPOSE_FILE`, else the first of `compose.yaml`, `compose.yml`, `docker-compose.yaml` and `docker-compose.yml` in the current directory together with its override file (`compose.override.yaml` and so on), and writes `main.pkl` (owner-only, since it can hold values from the environment). Variables are interpolated from the environment and the `.env` file beside the compose file. Names follow Compose's, so the configuration can take over what `docker compose up` made: see [Docker Compose](docker-compose.md) for what is converted. Settings that can't be converted are listed in comments at the top of the file and printed.

| Flag | Description |
|------|-------------|
| `-o`, `--output` | File to write (default `main.pkl`) |
| `-p`, `--project-name` | Project name (default the file's `name`, else its directory's name) |
| `--stdout` | Print the configuration instead of writing it |
| `--force` | Overwrite the output file if it exists (by default the command refuses) |
| `--profile` | Enable a profile (repeatable; default `COMPOSE_PROFILES`). Services whose profiles are all inactive are left out |
| `--import` | Add `imports` entries for the containers, networks, volumes and images that exist already (asking the Docker daemon), so the first apply adopts what `docker compose up` made |
| `--json` | Print `project`, `source`, `files`, `output`, `containers`, `networks`, `volumes`, `images`, `skipped` (services no active profile enables), `imports` and `warnings` (with `--stdout`, the configuration as `config`) |

## JSON Output

Most commands support `--json` for CI pipelines and tooling. Every object they print starts with `format_version`. [JSON output](json-output.md) describes each document and how the versions change.

`apply --json` and `destroy --json` print one document with `status` (`succeeded`), `summary`, `resources` (the count in state) and `outputs`. When the run fails they still print one, with `status` `failed`, the `error`, and `changes`: each resource that completed or failed (`address`, `action`, `status`, `duration_ms`, `error`), so a pipeline can see what changed before the failure; `resources` and `outputs` describe the partial state that was written. The exit code is 1 and the error is also printed to stderr.

### JSON events

`apply --json-events` and `destroy --json-events` print one JSON object per line as the run goes, for wrappers that show progress or record what a run did. Every line has `type` and `timestamp`:

| `type` | Fields |
|--------|--------|
| `start` | `command` (`apply` or `destroy`), `changes`, `imports`, `summary` |
| `resource` | `address`, `action` (`CREATE`, `UPDATE`, `REPLACE`, `DELETE`, `READ`, `IMPORT`), `status` (`started`, `completed`, `failed`), `duration_ms` (not on `started`), `error` (on `failed`) |
| `result` | `status` (`succeeded` or `failed`), `summary`, `resources`, `outputs` (sensitive outputs masked), `error` (on `failed`) |

A run with nothing to change prints only a `result`. A failed run ends with a `failed` result and exits 1; the `resource` lines before it say what was changed. Errors that stop a run before it starts (an invalid configuration, a held lock) are printed to stderr with no `result`. Events carry no inputs or outputs of resources, so sensitive values never appear.

```bash
picklr apply --auto-approve --json-events | jq -r 'select(.type == "resource" and .status != "started") | "\(.address) \(.status)"'
```

## Exit Codes

| Code | Meaning |
|------|---------|
| 0 | Success |
| 1 | Error (configuration, provider, or apply failure; `picklr check` with a failing check; `picklr test` with a failing run) |
| 2 | `picklr plan --detailed-exitcode` found changes (with `--refresh`, drift counts). Without the flag a plan with changes exits 0 |
