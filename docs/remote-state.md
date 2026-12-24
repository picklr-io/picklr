# Splitting infrastructure across configurations

One configuration for everything gets slow to plan and risky to apply: a change to an app's container shouldn't put the network at stake. Picklr lets you split infrastructure into several configurations, each with its own state, and connect them through outputs.

## Layout

A common split is by how often things change and who changes them:

```
infra/
  network/main.pkl   # VPCs, subnets, DNS zones: changes rarely
  data/main.pkl      # databases, buckets: reads network's outputs
  apps/main.pkl      # services: reads network's and data's outputs
```

Each directory is a configuration with its own `backend` (or `.picklr/state.pkl`), applied on its own. [`examples/remote-state`](../examples/remote-state) is a small working version.

## Exposing values

The configuration that owns a value exposes it as an output:

```pkl
// network/main.pkl
outputs {
  ["vpc_id"] = vpc.output("id")
  ["private_subnet_ids"] = new Listing { private_a.output("id"); private_b.output("id") }
}
```

Outputs are the interface between configurations: keep their names stable, and treat removing or renaming one like changing an API.

## Reading them

The configuration that uses them reads the other state with a `picklr_remote_state` data source and references its outputs with `outputValue`:

```pkl
// apps/main.pkl
import "picklr:/Backend.pkl"
import "picklr:/picklr/RemoteState.pkl"

local network = new RemoteState.State {
  name = "network"
  backend = new Backend.S3 { bucket = "acme-picklr-state"; key = "network/state.pkl" }
}

data { network }

resources {
  new EC2.SecurityGroup { name = "api"; vpcId = network.outputValue("vpc_id") }
  new EFS.MountTarget {
    name = "api-files"
    fileSystemId = files.output("id") // an EFS.FileSystem declared above
    subnetId = network.output("outputs[\"private_subnet_ids\"][0]")
  }
}
```

`backend` takes the same classes as a configuration's own [backend](state-management.md): `Local` (a path relative to the reading configuration), `S3`, `Gcs` or `Http`. The reading run needs read access to that state, with its own credentials and, if the state is encrypted, the same `PICKLR_STATE_ENCRYPTION_KEY`. Reading never takes the other state's lock or writes it.

As the mount target shows, a reference can reach inside an output with `output()` and a path.

## Workspaces

Set `workspace` to read another workspace's state. To pair workspaces up (prod reads prod, staging reads staging), pass the workspace in as an [external property](configuration.md#external-properties):

```pkl
local env = read("prop:env")

local network = new RemoteState.State {
  name = "network"
  backend = new Backend.S3 { bucket = "acme-picklr-state"; key = "network/state.pkl" }
  workspace = env
}
```

```bash
PICKLR_WORKSPACE=prod picklr apply -D env=prod
```

## Applying in order

The data source reads the other state every plan, so a configuration sees the outputs as they were last applied. Apply the configurations in dependency order (network, then data, then apps), and re-plan the readers after a change to an output they use: their plans show the resources that change because of it.

Until the other configuration has been applied, the outputs don't exist and references to them fail. `defaults` fills them in so the reader can plan (and CI can check it) before then:

```pkl
local network = new RemoteState.State {
  name = "network"
  backend = new Backend.Local { path = "../network/.picklr/state.pkl" }
  defaults { ["vpc_id"] = "vpc-pending" }
}
```

The state's own outputs always win over `defaults`.

## Secrets

Outputs the other configuration lists in `sensitiveOutputs` stay sensitive here: masked in plans, `show` and `state show`, and anything that uses one (a resource property or an output) is masked too. `picklr output <name>` still prints a value asked for by name. State files hold the real values, so protect the state of every configuration that reads secrets as well as the one that owns them.
