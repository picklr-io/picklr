# Picklr

Type-safe Infrastructure as Code built on Apple's [Pkl](https://pkl-lang.org/) configuration language and Go.

- **Type-safe resources.** Every resource is a Pkl class, so typos and wrong types fail at `validate` time, before anything touches your cloud.
- **Git-native, human-readable state.** State and plans are plain Pkl/JSON files with sorted keys that diff cleanly.
- **One language end to end.** Config, modules, policies and state all use Pkl.
- **Providers** for AWS (120+ resource types across EC2, S3, IAM, Lambda, RDS, ECS, EKS and more), Docker, zip archives, HTTP lookups, external programs, cloud-init user data, DNS lookups, local files and commands, random values, timestamps, TLS keys and certificates, and a null provider for testing.

## Install

Picklr needs the [`pkl` CLI](https://pkl-lang.org/main/current/pkl-cli/index.html) (0.25 or newer) on your `PATH`.

Download a binary from the [releases page](https://github.com/picklr-io/picklr/releases), or:

```bash
go install github.com/picklr-io/picklr/cmd/picklr@latest
```

## Quick start

```bash
mkdir my-infra && cd my-infra
picklr init
```

Edit `main.pkl`:

```pkl
amends "picklr:/Config.pkl"

import "picklr:/null/Resource.pkl" as Null

resources {
  new Null.Resource {
    name = "hello"
    triggers { ["message"] = "Hello from Picklr!" }
  }
}
```

Then:

```bash
picklr plan            # preview changes
picklr apply           # apply them (asks for confirmation)
picklr destroy         # tear everything down
```

Schemas are bundled in the binary and imported through the `picklr:` scheme, for example `import "picklr:/aws/S3.pkl"`. For editor completion, import the same schemas from the Pkl package published with each release (see [editor support](docs/getting-started.md#editor-support)).

## Commands

`init`, `validate`, `plan` (`--out`, `--json`, `--refresh`, `--target`), `apply`, `destroy`, `refresh`, `show`, `output`, `graph`, `import`, `state` (`list`, `show`, `mv`, `rm`), `taint`/`untaint`, `workspace`, `fmt`, `console`, `test`, `policy`, `migrate` (from Terraform state) and `version`. See the [CLI reference](docs/cli-reference.md).

## Documentation

- [Getting started](docs/getting-started.md)
- [Configuration guide](docs/configuration.md)
- [Providers](docs/providers.md)
- [State management](docs/state-management.md) (local, S3 backend, locking, encryption)
- [Splitting infrastructure across configurations](docs/remote-state.md)
- [Testing configurations](docs/testing.md)
- [CI/CD and the GitHub Action](docs/ci-cd.md)
- [JSON output](docs/json-output.md)
- [Architecture](docs/architecture.md)

Examples for every provider live in [`examples/`](examples/).

## Development

```bash
go build -o picklr ./cmd/picklr
go test ./...          # the end-to-end suite in test/e2e runs when pkl is installed
```

Releases are cut by pushing a `v*` tag; GoReleaser publishes binaries for Linux, macOS and Windows.
