# Testing configurations

`picklr test` checks what a configuration does without touching its real state: what it would plan for given inputs, what an apply produces, and what is left to do afterwards. Use it in CI next to `validate`, and when changing a shared configuration or module.

## Test files

A test file is a Pkl module amending `picklr:/Test.pkl`. `picklr test` runs every `.pkl` file in `tests/` next to the configuration, or the files and directories you name:

```
infra/
  main.pkl
  tests/
    sizing.pkl
    lifecycle.pkl
```

```pkl
// tests/sizing.pkl
amends "picklr:/Test.pkl"

runs {
  new {
    name = "dev gets one app server"
    expect {
      actions {
        ["null_resource.db"] = "CREATE"
        ["null_resource.app-1"] = "CREATE"
      }
      outputs { ["env"] = "dev" }
    }
  }
  new {
    name = "staging gets three"
    props { ["env"] = "staging"; ["replicas"] = "3" }
    expect { actions { ["null_resource.app-3"] = "CREATE" } }
  }
}
```

`configuration` names the configuration under test, relative to the test file (default `"../main.pkl"`).

## Runs

Each run evaluates the configuration with its own `props` (read with `read("prop:<name>")`, on top of any given with `-D`), plans it, and compares the result with `expect`. Anything `expect` leaves out isn't checked.

| Expectation | Compares |
|-------------|----------|
| `actions` | The planned action per address: `CREATE`, `UPDATE`, `REPLACE`, `DELETE`, `READ` (a data source read during apply) or `NOOP`. An address the configuration doesn't have fails. |
| `outputs` | Output values, as JSON (`1` equals `1.0`). A value not known until apply is `"(known after apply)"`. |
| `checks` | Each [check](configuration.md#checks): `pass`, `fail` or `unknown`. |
| `attributes` | After an apply run: resources' attributes by address, what the provider returned (like `id`) or else the configured value. |

`expectError` turns a run around: the configuration must fail to load or plan with an error containing that text. Use it to test Pkl constraints and validation:

```pkl
new {
  name = "replicas must be a number"
  props { ["replicas"] = "many" }
  expectError = "many"
}
```

## Apply runs

A run with `command = "apply"` applies its plan. A file's runs share a throwaway state: empty at first, held in memory, never the configuration's own. So a run after an apply plans against what it made:

```pkl
// tests/lifecycle.pkl
amends "picklr:/Test.pkl"

runs {
  new {
    name = "creates everything"
    command = "apply"
    expect {
      attributes { ["null_resource.db"] { ["id"] = "null-db" } }
      checks { ["not-prod"] = "pass" }
    }
  }
  new {
    name = "nothing left to do"
    expect { actions { ["null_resource.db"] = "NOOP" } }
  }
  new {
    name = "scaling up adds a server in place"
    command = "apply"
    props { ["replicas"] = "2" }
    expect { actions { ["null_resource.app-2"] = "CREATE"; ["null_resource.app-1"] = "NOOP" } }
  }
}
```

Apply runs make real resources with the configuration's providers and credentials, so point them at a test account, an emulator (the AWS provider's `endpoint`, for example moto or LocalStack) or the null and Docker providers. Whatever a file's runs applied is destroyed when the file ends, even after a failed run; if that destroy fails, a `(destroy)` result names what was left behind.

## Running

```bash
picklr test                         # every file in tests/
picklr test tests/sizing.pkl        # one file
picklr test --filter staging        # runs whose name contains "staging"
picklr test --json                  # a JSON report
```

Each run prints `PASS` or `FAIL` with every expectation that failed, then a count. The command exits 1 when any run fails, so it can gate a CI job. `--filter` skips the other runs, including apply runs that later runs in the file may depend on.

`--json` prints `passed`, `failed` and `runs` (each `file`, `run`, `command`, `passed` and `failures`); see [JSON output](json-output.md).

`examples/null-provider/tests` has a small example.
