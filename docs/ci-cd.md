# CI/CD Integration

Picklr integrates with CI/CD pipelines through saved plans, Markdown and JSON output, the GitHub Action, and policy checks.

## GitHub Actions

The repository is also a GitHub Action (`action.yml`). It installs `pkl` and a Picklr release binary (checked against the release's `checksums.txt`), then runs one command.

### Plan on pull requests, apply the saved plan on merge

```yaml
name: Infrastructure
on:
  pull_request:
  push:
    branches: [main]

permissions:
  contents: read
  pull-requests: write   # to comment the plan

concurrency:
  group: infrastructure   # one plan or apply against the state at a time
  cancel-in-progress: false

jobs:
  plan:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
      - id: plan
        uses: picklr-io/picklr@v0.55.0
        with:
          command: plan
          working-directory: infrastructure
          version: v0.55.0
      - if: github.event_name == 'push' && steps.plan.outputs.has-changes == 'true'
        uses: actions/upload-artifact@v4
        with:
          name: picklr-plan
          path: ${{ steps.plan.outputs.plan-file }}

  apply:
    runs-on: ubuntu-latest
    needs: plan
    if: github.event_name == 'push' && needs.plan.outputs.has-changes == 'true'
    environment: production   # require a reviewer before applying, if you like
    steps:
      - uses: actions/checkout@v4
      - uses: actions/download-artifact@v4
        with:
          name: picklr-plan
          path: ${{ runner.temp }}/plan
      - uses: picklr-io/picklr@v0.55.0
        with:
          command: apply
          working-directory: infrastructure
          version: v0.55.0
          plan-file: ${{ runner.temp }}/plan/picklr-plan.json
```

For the `apply` job's condition to see `has-changes`, expose it from the plan job:

```yaml
  plan:
    outputs:
      has-changes: ${{ steps.plan.outputs.has-changes }}
```

On a pull request the plan is posted as a comment, rendered by `picklr show <plan-file> --markdown` (sensitive values masked, long plans shortened to fit a comment). Each new push edits that comment instead of adding another; plans for different `working-directory` values get separate comments. The plan is also written to the job summary.

The uploaded plan file holds the real values of sensitive properties: set `PICKLR_STATE_ENCRYPTION_KEY` (from a secret) on both jobs and Picklr encrypts it, or keep the artifact's retention short.

Applying a saved plan applies exactly what was planned and needs no `auto-approve`: the plan file is the approval. If the state changed after the plan was saved (another apply, a `state` command), the apply is refused and you plan again.

### Action inputs

| Input | Default | Description |
|-------|---------|-------------|
| `command` | `plan` | Picklr command to run (`plan`, `apply`, `destroy`, `validate`, ...) |
| `working-directory` | `.` | Directory holding `main.pkl` |
| `version` | `latest` | Picklr release to install, e.g. `v0.55.0`. Pin it, so a new release can't change a plan |
| `plan-file` | | `plan`: where to save the plan (default: in the runner temp directory). `apply`: the saved plan to apply |
| `auto-approve` | `false` | `apply` without a plan file, and `destroy`: skip the confirmation |
| `targets` | | Comma-separated `--target` addresses, types or patterns |
| `comment` | `true` | `plan`: comment the plan on the pull request |
| `github-token` | `github.token` | Token for downloading Picklr and commenting |
| `pkl-version` | `0.30.0` | `pkl` CLI to install when it isn't on `PATH` |

### Action outputs

| Output | Description |
|--------|-------------|
| `exit-code` | Exit code of the command. For `plan`: 0 no changes, 2 changes (`--detailed-exitcode`); the step only fails on an error |
| `has-changes` | `plan`: `true` when there is anything to apply |
| `plan-file` | `plan`: path of the saved plan |
| `plan-markdown` | `plan`: the plan as Markdown (masked) |
| `plan-json` | `plan`: the plan as JSON (masked) |

### Things to set up

- **State.** A runner's disk is thrown away, so set a remote `backend` (S3, GCS or HTTP) in `main.pkl`; see [state management](state-management.md). Locking keeps two applies from writing at once; the `concurrency` group above also queues runs instead of failing on a held lock.
- **Credentials.** Picklr uses the provider's usual sources. For AWS, prefer OIDC with `aws-actions/configure-aws-credentials` (`role-to-assume`) before the Picklr step, over long-lived keys in secrets.
- **Plugins.** Providers declared in `requiredProviders` with a `source` and `checksums` are installed by `picklr init` or `picklr providers install`; run one before planning, and commit `.picklr/providers.lock` so CI verifies the same binaries.
- **Properties.** `-D` values can come from `PICKLR_PROP_<key>` environment variables, e.g. `env: { PICKLR_PROP_environment: prod }` on the step.
- **Workspaces.** Set `PICKLR_WORKSPACE` on the job to plan and apply a workspace without `workspace select`.

### Without the action

```bash
picklr plan --detailed-exitcode -o plan.json; code=$?
[ "$code" -eq 1 ] && exit 1
picklr show plan.json --markdown > plan.md   # post this as a comment
# later, with the same plan.json:
picklr apply plan.json
```

## JSON Output for Pipelines

All commands support `--json` for machine-readable output:

```bash
# Save plan to file
picklr plan --json > plan.json

# Apply a saved plan
picklr apply plan.json --auto-approve --json
```

The JSON output includes structured data suitable for parsing with `jq` or programmatic consumption:

```bash
# Count resources to be created
picklr plan --json | jq '.summary.create'

# List addresses of changes
picklr plan --json | jq '.changes[].address'
```

## Detecting drift on a schedule

`picklr plan --detailed-exitcode` exits 0 when the infrastructure matches the configuration, 1 on an error and 2 when there are changes, so a scheduled job can fail or alert on drift without parsing output:

```bash
picklr plan --refresh --detailed-exitcode
case $? in
  0) echo "up to date" ;;
  2) echo "drift or pending changes"; exit 1 ;;
  *) exit 1 ;;
esac
```

## Policy Checks

Run policy checks against a plan before applying:

```bash
# Generate plan
picklr plan --json > plan.json

# Check against policies
picklr policy-check plan.json
```

### Policy File Format

```json
{
  "rules": [
    {
      "name": "no-public-buckets",
      "description": "S3 buckets must not be public",
      "resource_type": "aws:S3.Bucket",
      "type": "property_not_equals",
      "property": "acl",
      "value": "public-read",
      "severity": "error"
    },
    {
      "name": "require-tags",
      "description": "All EC2 instances must have Name tag",
      "resource_type": "aws:EC2.Instance",
      "type": "require_property",
      "property": "tags.Name",
      "severity": "warning"
    },
    {
      "name": "no-destroy-prod",
      "description": "Cannot destroy resources in production",
      "type": "deny_action",
      "action": "DELETE",
      "severity": "error"
    }
  ]
}
```

### Policy Types

| Type | Description |
|------|-------------|
| `deny_action` | Block specific actions (CREATE, UPDATE, DELETE, REPLACE) |
| `property_equals` | Require a property to have a specific value (an unset property fails) |
| `property_not_equals` | Require a property to NOT have a specific value |
| `require_property` | Require a property to be present on creates, updates and replacements |

`property` can be a dotted path into nested values (`tags.Name`). An unknown `type` (also accepted as `condition`) is an error, so a typo can't silently disable a rule.

### Severity Levels

- **error** — Fails the policy check (non-zero exit code)
- **warning** — Prints a warning but doesn't fail

## Pipeline Patterns

### Plan on PR, Apply on Merge

See [the workflow above](#plan-on-pull-requests-apply-the-saved-plan-on-merge). With other CI systems, the same steps are:

```bash
# On a pull request: save the plan, check it, and show it to reviewers
picklr plan --detailed-exitcode -o plan.json || [ $? -eq 2 ]
picklr policy-check plan.json
picklr show plan.json --markdown > plan.md

# After merge: apply exactly the reviewed plan (or plan again and apply that)
picklr apply plan.json
```

### Multi-Environment

```yaml
strategy:
  matrix:
    environment: [dev, staging, prod]

steps:
  - run: picklr apply --auto-approve
    env:
      PICKLR_WORKSPACE: ${{ matrix.environment }}
```

### Drift Detection

Schedule periodic drift checks:

```yaml
on:
  schedule:
    - cron: '0 */6 * * *'  # Every 6 hours

jobs:
  drift:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
      - run: |
          picklr plan --refresh --detailed-exitcode
          code=$?
          if [ "$code" -eq 2 ]; then echo "Drift detected!"; fi
          exit "$code"
```
