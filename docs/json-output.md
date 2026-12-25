# JSON output

Most commands take `--json` for scripts and CI. This page describes what they print and how the formats are versioned.

## Versioning

Every JSON object a command prints starts with `format_version`, currently `"1.3"`. Saved plan files (`plan -o`) and the first `--json-events` line have it too.

- The **minor** number goes up when fields are added. Ignore fields you don't know.
- The **major** number goes up when a field is removed, renamed or changes meaning. Check it before relying on a field:

```bash
picklr plan --json | jq -e '.format_version | startswith("1.")' > /dev/null || { echo "unsupported plan format"; exit 1; }
```

There are two exceptions:

- Commands that print a list print a bare JSON array, with no version: `check`, `state list`, `state show` with several matches, `state backups` and `audit`. The entries' fields follow the same rules.
- `output --json` prints your outputs as they are, so no key is added to them.

Sensitive values are masked (`"(sensitive value)"`) in everything printed. Saved plan files keep real values, because `apply` needs them, so treat them as secrets. They are written owner-only, and when `PICKLR_STATE_ENCRYPTION_KEY` is set they are encrypted like state (starting `# PICKLR_ENCRYPTED_STATE` instead of `{`); `show <plan-file> --json` prints the decrypted, masked plan.

## Documents

| Command | Document |
|---------|----------|
| `plan --json`, `show <plan-file> --json`, `plan -o <file>` | [Plan](#plan) |
| `show --json` | [State](#state) |
| `apply --json`, `destroy --json` | [Apply result](#apply-result) |
| `apply`/`destroy --json-events` | [Events](cli-reference.md#json-events), one object per line |
| `validate --json` | `valid`, `resources`, `data_sources`, `outputs`, `error` (when invalid; exits 1) |
| `refresh --json` | `resources` and `data_sources` (each `address`, `status`, details), `drifted`, `deleted`, `data_changed`, `failed`, `state_written` |
| `state show <address> --json` | `address`, `type`, `name`, `provider`, `inputs`, `outputs` (data sources add `"mode": "data"`) |
| `state list --json` | Array of `address`, `type`, `name`, `provider` |
| `state encryption --json` | `workspace`, `key_set`, `ok`, `files` (each `file`, `serial` for backups, `format`: `plain`/`v1`/`v2`/`unknown`, `opens`, `ok`, `error`) |
| `state encryption --all-workspaces --json` | An array of the reports above, one per workspace (not versioned, like other arrays) |
| `state lock-info --json` | `workspace`, `locked`, `where`, and when locked `id`, `who`, `created`, `stale` (local backend: the holder has exited) |
| `graph --json` | `nodes`, `edges` (`from`, `to`, `kind`), `order` |
| `providers --json` | `providers` (each `name`, `alias` for another configuration of a provider, `builtin`, `source`, `plugin`, `required`, `settings`, `config`, `state`) |
| `providers install --json` | `providers` (one install result each) |
| `workspace list --json`, `workspace show --json` | `workspaces`, `current`, `selected_by` / `name`, `selected_by` |
| `test --json` | `passed`, `failed`, `runs` (each `file`, `run`, `command`, `passed`, `failures`) |
| `policy-check --json` | `violations`, `errors`, `warnings`, `passed` |
| `import --dry-run --json`, `migrate-from-terraform --json`, `migrate-from-compose --json`, `state replace-provider --json` | Described with each command in the [CLI reference](cli-reference.md) |
| `version --json` | `version`, `commit`, `modified`, `go_version`, `platform`, `providers` |

## Plan

```json
{
  "format_version": "1.3",
  "metadata": {"timestamp": "2026-12-24T17:27:15Z", "state_lineage": "263d...", "state_serial": 0},
  "changes": [
    {
      "address": "null_resource.db",
      "action": "CREATE",
      "resource": {"type": "null_resource", "name": "db", "provider": "null", "properties": {"triggers": {"version": "1"}}},
      "diff": {"triggers": {"after": {"version": "1"}, "action": "create"}}
    }
  ],
  "summary": {"create": 1, "update": 0, "delete": 0, "replace": 0, "noop": 0, "read": 0}
}
```

- `action` is one of `CREATE`, `UPDATE`, `REPLACE`, `DELETE` or `READ` (a data source read during apply).
- `resource` is the desired resource. `prior` is what state records, for updates, replacements and deletes.
- `provider` is the provider configuration: `"aws.west"` for a resource with `providerAlias = "west"`, which also carries `provider_alias`. A replacement whose `prior.provider` differs is a move to another configuration. Added in 1.2, with `alias` in `providers --json`.
- `diff` maps each changed attribute to its `before`, `after` and `action`. Values not known until apply are `"(known after apply)"`. `forces_replacement` marks the attributes that make a `REPLACE`; an attribute whose value is unchanged but whose contents changed (a `docker_image`'s `buildContext` files) appears with action `noop` and `forces_replacement`. Added in 1.3, as are `secretKey` and `registryPassword:*` provider settings masked in plan and state documents.
- `metadata.state_serial` is the state serial the plan was made against. `apply` refuses a saved plan when state has moved on.
- With Config.pkl `checks`, the plan carries `checks` (the definitions apply tests) and `check_results`: each check's `name`, `status` (`pass`, `fail`, or `unknown` when the value isn't known until apply), `value` (left out when it refers to a sensitive attribute) and `message`. Added in 1.1.
- When they apply, the plan also carries `output_changes`, `data` (reads made while planning), `imports`, `moves`, `forget` and `protect`; refresh-only plans have `refresh_only`, `drifted` and `refreshed_state` (a state document).

## State

`show --json` prints the state of the current workspace:

```json
{
  "format_version": "1.3",
  "version": 1,
  "serial": 3,
  "lineage": "263d...",
  "resources": [
    {"type": "null_resource", "name": "db", "provider": "null", "inputs": {...}, "inputs_hash": "c83b...", "outputs": {"id": "null-db"}, "dependencies": ["null_resource.base"]}
  ],
  "data": [],
  "outputs": {"greeting": "hi"},
  "providers": {}
}
```

`sensitive`, `prevent_destroy` and `sensitive_outputs` appear when set. Before format 1.0 this document used Go field names (`Resources`, `InputsHash`, ...).

## Apply result

```json
{"format_version": "1.3", "status": "succeeded", "summary": {"create": 2, ...}, "resources": 2, "outputs": {...}}
```

With Config.pkl `checks`, a successful apply adds `checks`: what testing each one against the new state found, in the `check_results` form above (added in 1.1). `picklr check --json` prints the same list.

A failed run prints `status` `failed`, the `error`, and `changes`: each resource that completed or failed (`address`, `action`, `status`, `duration_ms`, `error`). It exits 1. `resources` and `outputs` then describe the partial state that was written.
