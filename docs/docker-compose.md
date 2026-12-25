# Migrating from Docker Compose

`picklr migrate-from-compose` turns a Compose file into a `main.pkl` that manages the same containers, networks and volumes with the [Docker provider](providers.md). Review the result, then run `picklr plan`.

```bash
cd my-app            # where compose.yaml lives
picklr migrate-from-compose
picklr plan
```

## Names

Resources get the names Compose gives them, so they line up with what `docker compose up` created:

| Compose | Picklr |
|---------|--------|
| network `front` in project `shop` | `docker_network` named `shop_front` (or the network's `name`) |
| volume `data` | `docker_volume` named `shop_data` (or the volume's `name`) |
| service `web` | `docker_container` named `shop-web-1` (or its `container_name`) |
| services without `networks` | join `shop_default`, which is added when used |
| `external: true` networks and volumes | used by name, not created |

The project name is `--project-name`, else the file's top-level `name`, else the directory's name, lowercased to the characters Compose allows.

## Variables

`${VAR}`, `$VAR`, `${VAR:-default}`, `${VAR-default}`, `${VAR:+alt}`, `${VAR+alt}`, `${VAR:?error}` and `$$` work as in Compose. Values come from the environment, then the `.env` file beside the compose file. An unset variable becomes an empty string with a warning. The converted file holds the resolved values, so it can contain secrets: it is written owner-only.

## What is converted

| Service key | Becomes |
|-------------|---------|
| `image` | `image` |
| `command`, `entrypoint` | `command`, `entrypoint` (a string is split like a shell would) |
| `environment`, `env_file` | `env` |
| `ports` (short and long syntax, ranges) | `publish` entries |
| `volumes` (bind, named volume, tmpfs; short and long syntax) | `mounts`, with named volumes referenced by `ptr://` |
| `networks` (list or map with `aliases`, `ipv4_address`) | `networks`, `networkAliases`, `ipv4Address` |
| `network_mode` | `networkMode` (`service:web` becomes `container:<web's name>`) |
| `restart` | `restart` (Docker's retry count in `on-failure:N` is dropped, with a warning) |
| `labels` | `labels` |
| `depends_on` | `dependsOn` (start order only: conditions aren't waited for) |
| `hostname`, `working_dir`, `user`, `mac_address` | `hostname`, `workingDir`, `user`, `macAddress` |
| `stop_signal`, `stop_grace_period` | `stopSignal`, `stopTimeout` |
| `init`, `privileged`, `read_only`, `tty`, `stdin_open` | the same settings in camel case |
| `dns`, `dns_search`, `extra_hosts` | `dns`, `dnsSearch`, `extraHosts` |
| `cap_add`, `cap_drop`, `security_opt`, `group_add` | `capAdd`, `capDrop`, `securityOpt`, `groupAdd` |
| `sysctls`, `ulimits`, `devices`, `shm_size` | `sysctls`, `ulimits`, `devices`, `shmSize` |
| `healthcheck` | `healthcheck` (a string `test` runs with `CMD-SHELL`; `disable` and `NONE` are reported, and the image's own check stays) |
| `logging` | `logging` |
| `secrets` | `secrets`, for top-level secrets with a `file` (mounted at `/run/secrets/<name>` unless `target` says otherwise) |
| `mem_limit`, `mem_reservation`, `memswap_limit`, `cpus`, `cpu_shares`, `cpuset`, `pids_limit` | `memory`, `memoryReservation`, `memorySwap`, `cpus`, `cpuShares`, `cpusetCpus`, `pidsLimit` |
| `deploy.resources` | `limits.memory`, `limits.cpus`, `limits.pids` and `reservations.memory` as above (as `docker compose up` applies them); the rest of `deploy` is reported |

Networks convert `driver`, `driver_opts`, `internal`, `attachable`, `enable_ipv6`, `ipam` and `labels`; volumes `driver`, `driver_opts` and `labels`.

Anything else, such as anonymous volumes, `deploy.replicas`, `profiles`, `configs` or `build`, is listed in a comment at the top of the generated file and printed by the command, so you can decide what to do with it.
