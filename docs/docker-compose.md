# Migrating from Docker Compose

`picklr migrate-from-compose` turns a Compose file into a `main.pkl` that manages the same containers, networks and volumes with the [Docker provider](providers.md). Review the result, then run `picklr plan`.

```bash
cd my-app            # where compose.yaml lives
picklr migrate-from-compose --import
picklr plan
```

Write `main.pkl` beside the compose file: relative paths (bind mounts, build contexts, secret files) are kept as they are, so they resolve from the same directory.

## Taking over a running project

If `docker compose up` already created the project, add `--import`. The command asks the Docker daemon (from `DOCKER_HOST` and the other usual variables) which of the containers, networks, volumes and built images exist, and adds an `imports` entry for each one. The first `picklr apply` then adopts them instead of trying to create them again, and changes only what differs from the configuration. A project converted this way normally plans no changes:

```bash
picklr migrate-from-compose --import
picklr apply          # imports 5, changes nothing
docker compose ls     # Compose still lists the project: stop using it for these resources
```

After that, manage the resources with Picklr only. `docker compose down` would remove them behind Picklr's back, and the next plan would create them again.

## Builds

A service with `build` gets a `docker_image` with the same name Compose gives it (the service's `image`, else `<project>-<service>`), and the container depends on it, so the image is built first. `context`, `dockerfile`, `args`, `labels`, `target`, `tags`, `no_cache`, `pull`, `cache_from`, `network`, `extra_hosts`, `shm_size` and a single entry in `platforms` are converted. Remote contexts (Git URLs) and other build keys, such as `ssh` or `secrets`, are reported.

## Files

Like `docker compose`, the command reads the files named on the command line, merged in order (later files override earlier ones). Without arguments it reads the files `COMPOSE_FILE` lists (separated by `:`, or `;` on Windows, or `COMPOSE_PATH_SEPARATOR`). Without that, it reads `compose.yaml` (or `compose.yml`, `docker-compose.yaml`, `docker-compose.yml`) together with its override file, `compose.override.yaml` and so on, when one exists:

```bash
picklr migrate-from-compose                                   # compose.yaml + compose.override.yaml
picklr migrate-from-compose compose.yaml compose.prod.yaml -o prod/main.pkl
```

Files merge with Compose's rules. Maps such as `environment` and `labels` merge by key, whether they are written as maps or as lists. `command`, `entrypoint`, `image` and a healthcheck's `test` are replaced. `volumes` and `devices` merge by target path, and `secrets` and `configs` by name. `networks` and `depends_on` merge by name. Other lists, such as `ports`, `dns` and `cap_add`, are appended without duplicates. The `.env` file and the default project name come from the first file's directory. Relative paths are kept as written, so paths in an override or extended file in another directory aren't rebased.

## Profiles

Services with `profiles` are converted only when one of their profiles is active, as with `docker compose up`. Enable profiles with `--profile` (repeatable) or `COMPOSE_PROFILES` (comma-separated); `*` enables them all. Services left out are listed at the top of the generated file. A service that depends on one of them is reported.

```bash
picklr migrate-from-compose --profile debug --profile tools
```

## Names

Resources get the names Compose gives them, so they line up with what `docker compose up` created:

| Compose | Picklr |
|---------|--------|
| network `front` in project `shop` | `docker_network` named `shop_front` (or the network's `name`) |
| volume `data` | `docker_volume` named `shop_data` (or the volume's `name`) |
| service `web` | `docker_container` named `shop-web-1` (or its `container_name`) |
| `scale: 3` or `deploy.replicas: 3` | three containers, `shop-web-1` to `shop-web-3` (a service with `container_name` gets one, and a warning) |
| services without `networks` | join `shop_default`, which is added when used |
| `external: true` networks and volumes | used by name, not created |

The project name is `--project-name`, else the file's top-level `name`, else the directory's name, lowercased to the characters Compose allows.

## Variables

`${VAR}`, `$VAR`, `${VAR:-default}`, `${VAR-default}`, `${VAR:+alt}`, `${VAR+alt}`, `${VAR:?error}` and `$$` work as in Compose. Values come from the environment, then the `.env` file beside the compose file. An unset variable becomes an empty string with a warning. The converted file holds the resolved values, so it can contain secrets: it is written owner-only. Configs and secrets read from an `environment` variable are the exception: the file reads the variable when it is evaluated (`read("env:NAME")`), so it must be set for `plan` and `apply`.

## What is converted

| Service key | Becomes |
|-------------|---------|
| `image` | `image` |
| `command`, `entrypoint` | `command`, `entrypoint` (a string is split like a shell would) |
| `environment`, `env_file` | `env`. `env_file` paths are relative to the project directory, and `required: false` entries may be missing. An entry without a value (`- TOKEN`) takes the variable from the environment or `.env`, as Compose does, and is left out with a warning when it isn't set |
| `ports` (short and long syntax, ranges) | `publish` entries |
| `volumes` (bind, named volume, tmpfs; short and long syntax) | `mounts`, with named volumes referenced by `ptr://`. An anonymous volume (`- /data`) becomes a volume Picklr creates, named `<project>_<service>_<path>` (shared by a service's replicas); with `--import`, the data in Compose's anonymous volume isn't carried over |
| `networks` (list or map with `aliases`, `ipv4_address`) | `networks`, `networkAliases`, `ipv4Address` |
| `network_mode` | `networkMode` (`service:web` becomes `container:<web's name>`, and the container depends on web's) |
| `volumes_from` | `volumesFrom` (a service becomes the name of its container, which the container depends on; `container:<name>` stays the name) |
| `pid`, `ipc`, `userns_mode`, `cgroup_parent`, `runtime` | `pidMode`, `ipcMode`, `usernsMode`, `cgroupParent`, `runtime` (`service:` as for `network_mode`) |
| `uts`, `tmpfs` | `utsMode`, `tmpfs` (`path:options` entries as path to options) |
| `links`, `external_links` | `links` (alias to container; a linked service's container becomes a dependency) |
| `cgroup`, `device_cgroup_rules` | `cgroupnsMode`, `deviceCgroupRules` |
| `annotations`, `post_start`, `pre_stop` | `annotations`, `postStart`, `preStop` |
| `restart` | `restart` (Docker's retry count in `on-failure:N` is dropped, with a warning) |
| `deploy.restart_policy` | `restart`, when `restart` isn't set: condition `any` (the default) is `always`, `on-failure` is `on-failure`, `none` is `no`; `max_attempts`, `delay` and `window` are reported |
| `platform`, `domainname` | `platform`, `domainname` |
| `gpus`, `deploy.resources.reservations.devices` | `gpus` (`count`, `device_ids`, `driver`, `capabilities`, `options`) |
| `pull_policy` | `pullPolicy` for `always` and `never` (`missing`/`if_not_present` is the default; `build` is covered by the service's `docker_image`; `daily`, `weekly` and `every_<duration>` are reported) |
| `labels`, `label_file` | `labels` (files relative to the project directory, read in order; `labels` wins) |
| `depends_on` | `dependsOn`. With `condition: service_healthy` the dependency gets `wait = true`, so apply creates the dependent only once it is healthy. With `service_completed_successfully` it gets `mustRun = false`, since it is meant to exit, but Picklr doesn't wait for it to finish (reported). A `required: false` dependency on a service no active profile enables isn't reported |
| `hostname`, `working_dir`, `user`, `mac_address` | `hostname`, `workingDir`, `user`, `macAddress` |
| `stop_signal`, `stop_grace_period` | `stopSignal`, `stopTimeout` |
| `init`, `privileged`, `read_only`, `tty`, `stdin_open` | the same settings in camel case |
| `dns`, `dns_search`, `dns_opt`, `extra_hosts` | `dns`, `dnsSearch`, `dnsOptions`, `extraHosts` |
| `cap_add`, `cap_drop`, `security_opt`, `group_add` | `capAdd`, `capDrop`, `securityOpt`, `groupAdd` |
| `sysctls`, `ulimits`, `devices`, `shm_size` | `sysctls`, `ulimits`, `devices`, `shmSize` |
| `healthcheck` | `healthcheck` (a string `test` runs with `CMD-SHELL`; `disable` and `NONE` become `disable = true`, which turns off the image's check) |
| `logging` | `logging` |
| `configs` | read-only bind `mounts` of top-level configs with a `file`, at `/<name>` unless `target` says otherwise; `content` and `environment` configs become container `uploads` at the same path (mode from the entry's `mode`, else 0444; `uid` and `gid` are reported) |
| `extends` | resolved first: the service is merged over the one it extends (in the same file, or in `file`, relative to the extending file), with the same rules as override files |
| `secrets` | `secrets`, for top-level secrets with a `file` (mounted at `/run/secrets/<name>` unless `target` says otherwise); `environment` secrets become container `uploads` at the same path, marked sensitive |
| `mem_limit`, `mem_reservation`, `memswap_limit`, `cpus`, `cpu_shares`, `cpuset`, `cpu_period`, `cpu_quota`, `pids_limit` | `memory`, `memoryReservation`, `memorySwap`, `cpus`, `cpuShares`, `cpusetCpus`, `cpuPeriod`, `cpuQuota`, `pidsLimit` |
| `oom_score_adj`, `oom_kill_disable`, `mem_swappiness` | `oomScoreAdj`, `oomKillDisable`, `memorySwappiness` |
| `blkio_config` | `blkioWeight`, `blkioWeightDevice`, `blkioDeviceReadBps`, `blkioDeviceWriteBps`, `blkioDeviceReadIops`, `blkioDeviceWriteIops` (device path to limit) |
| `deploy.resources` | `limits.memory`, `limits.cpus`, `limits.pids` and `reservations.memory` as above (as `docker compose up` applies them); the rest of `deploy` is reported |

Networks convert `driver`, `driver_opts`, `internal`, `attachable`, `enable_ipv6`, `ipam` and `labels`; volumes `driver`, `driver_opts` and `labels`.

Extension fields (`x-` keys, used with YAML anchors) are ignored, as Compose ignores them. Anything else, such as `deploy.placement`, is listed in a comment at the top of the generated file and printed by the command, so you can decide what to do with it.
