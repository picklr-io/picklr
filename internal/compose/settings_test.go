package compose

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConvert_ContainerSettings(t *testing.T) {
	p, out := convert(t, `
services:
  app:
    image: alpine
    hostname: app1
    working_dir: /srv
    user: "1000:1000"
    stop_signal: SIGINT
    stop_grace_period: 1m30s
    init: true
    read_only: true
    tty: true
    stdin_open: true
    dns: 1.1.1.1
    dns_search: [corp.example]
    extra_hosts: ["db:10.0.0.5", "v6=::1", "legacy:2001:db8::1"]
    cap_add: [NET_ADMIN]
    cap_drop: [ALL]
    security_opt: ["no-new-privileges:true"]
    group_add: [audio]
    sysctls: ["net.core.somaxconn=1024"]
    ulimits: {nproc: 65535, nofile: {soft: 1024, hard: 4096}}
    devices: ["/dev/fuse", "/dev/snd:/dev/sound:r", {source: /dev/net/tun, target: /dev/net/tun, permissions: rw}]
    shm_size: 256m
    healthcheck: {test: "wget -q -O- localhost", interval: 10s, retries: 5, start_interval: 1s}
    logging: {driver: json-file, options: {max-size: 10m}}
    secrets: [api_key, {source: db_pass, target: /etc/db}]
    mem_limit: 512m
    memswap_limit: -1
    cpu_shares: 512
    deploy:
      replicas: 2
      resources:
        limits: {cpus: "0.5", pids: 100}
        reservations: {memory: 128m, devices: []}
secrets:
  api_key: {file: ./api_key.txt}
  db_pass: {file: ./db.txt}
  from_env: {environment: TOKEN}
  ext: {external: true}
`, nil)
	for _, want := range []string{
		`hostname = "app1"`, `workingDir = "/srv"`, `user = "1000:1000"`, `stopSignal = "SIGINT"`,
		"stopTimeout = 90.s", "init = true", "readOnly = true", "tty = true", "stdinOpen = true",
		"dns {\n        \"1.1.1.1\"", `"corp.example"`,
		`["db"] = "10.0.0.5"`, `["v6"] = "::1"`, `["legacy"] = "2001:db8::1"`,
		`"NET_ADMIN"`, `"ALL"`, `"no-new-privileges:true"`, `"audio"`,
		`["net.core.somaxconn"] = "1024"`,
		"[\"nproc\"] {\n          soft = 65535\n        }",
		"[\"nofile\"] {\n          soft = 1024\n          hard = 4096",
		"hostPath = \"/dev/fuse\"\n        }",
		"hostPath = \"/dev/snd\"\n          containerPath = \"/dev/sound\"\n          permissions = \"r\"",
		"hostPath = \"/dev/net/tun\"\n          permissions = \"rw\"",
		"shmSize = 256.mib",
		"test {\n          \"CMD-SHELL\"\n          \"wget -q -O- localhost\"",
		`interval = "10s"`, "retries = 5", `startInterval = "1s"`,
		`driver = "json-file"`, `["max-size"] = "10m"`,
		"source = \"api_key\"\n          target = \"/run/secrets/api_key\"\n          file = \"./api_key.txt\"",
		"target = \"/etc/db\"\n          file = \"./db.txt\"",
		"memory = 512.mib", `memorySwap = "unlimited"`, "cpuShares = 512",
		"cpus = 0.5", "pidsLimit = 100", "memoryReservation = 128.mib",
	} {
		assert.Contains(t, out, want)
	}
	warnings := strings.Join(p.Warnings, "\n")
	assert.Equal(t, []string{"myapp-app-1", "myapp-app-2"}, names(p.Containers), "deploy.replicas")
	assert.Contains(t, warnings, "secrets.ext (only file and environment secrets are converted)")
	assert.NotContains(t, warnings, "secrets.from_env")
	assert.NotContains(t, warnings, "reservations.devices", "converted to gpus")
	assert.NotContains(t, warnings, "services.app.hostname")
}

func TestConvert_HealthcheckDisabled(t *testing.T) {
	p, out := convert(t, `
services:
  a: {image: alpine, healthcheck: {disable: true}}
  b: {image: alpine, healthcheck: {test: [NONE]}}
  c: {image: alpine, healthcheck: {test: [CMD, true], interval: soon}}
`, nil)
	assert.Equal(t, 3, strings.Count(out, "healthcheck {"))
	assert.Equal(t, 2, strings.Count(out, "healthcheck {\n        disable = true\n      }"), "disable and test NONE turn off the image's health check")
	assert.Equal(t, []string{`services.c.healthcheck.interval "soon"`}, p.Warnings)
}

func TestConvert_Namespaces(t *testing.T) {
	p, out := convert(t, `
services:
  db: {image: postgres, ipc: shareable}
  tool:
    image: alpine
    pid: "service:db"
    ipc: "service:db"
    userns_mode: host
    cgroup_parent: picklr.slice
    runtime: runc
  debug: {image: alpine, pid: host, ipc: "container:other"}
`, nil)
	for _, want := range []string{
		`ipcMode = "shareable"`, `pidMode = "container:myapp-db-1"`, `ipcMode = "container:myapp-db-1"`,
		`usernsMode = "host"`, `cgroupParent = "picklr.slice"`, `runtime = "runc"`,
		`pidMode = "host"`, `ipcMode = "container:other"`,
		"dependsOn {\n        \"docker_container.myapp-db-1\"\n      }",
	} {
		assert.Contains(t, out, want)
	}
	assert.Empty(t, p.Warnings)
}

func TestConvert_VolumesFrom(t *testing.T) {
	p, out := convert(t, `
services:
  data: {image: alpine, volumes: [/data]}
  app:
    image: alpine
    volumes_from: ["data:ro", "container:legacy", "container:other:rw", "missing"]
`, nil)
	for _, want := range []string{
		"volumesFrom {\n        \"myapp-data-1:ro\"\n        \"legacy\"\n        \"other:rw\"\n      }",
		"dependsOn {\n        \"docker_container.myapp-data-1\"\n      }",
	} {
		assert.Contains(t, out, want)
	}
	assert.Contains(t, strings.Join(p.Warnings, "\n"), "services.app.volumes_from missing is not a service")
}

func TestConvert_DependencyConditions(t *testing.T) {
	p, out := convert(t, `
services:
  db: {image: postgres, healthcheck: {test: pg_isready}}
  migrate: {image: app, command: migrate}
  web:
    image: app
    depends_on:
      db: {condition: service_healthy}
      migrate: {condition: service_completed_successfully}
      debug: {condition: service_started, required: false}
  debug: {image: alpine, profiles: [debug]}
`, nil)
	db := out[strings.Index(out, `["myapp-db-1"]`):strings.Index(out, `["myapp-migrate-1"]`)]
	assert.Contains(t, db, "wait = true")
	migrate := out[strings.Index(out, `["myapp-migrate-1"]`):strings.Index(out, `["myapp-web-1"]`)]
	assert.Contains(t, migrate, "mustRun = false")
	web := out[strings.Index(out, `["myapp-web-1"]`):]
	assert.NotContains(t, web, "wait = true")
	assert.Equal(t, []string{"services.web waits for migrate to complete; Picklr creates migrate first but doesn't wait for it to exit"}, p.Warnings,
		"no warning for the optional dependency on a service no profile enables")
}

func TestConvert_CPUAndIO(t *testing.T) {
	p, out := convert(t, `
services:
  app:
    image: alpine
    cpu_period: 50000
    cpu_quota: 25000
    blkio_config: {weight: 300, device_read_bps: [{path: /dev/sda, rate: 1mb}]}
  bad: {image: alpine, cpu_quota: 10, blkio_config: {weight: 5}}
`, nil)
	for _, want := range []string{"cpuPeriod = 50000", "cpuQuota = 25000", "blkioWeight = 300"} {
		assert.Contains(t, out, want)
	}
	assert.ElementsMatch(t, []string{
		`services.bad.cpu_quota "10"`, `services.bad.blkio_config.weight "5"`,
	}, p.Warnings)
}

func TestConvert_OOM(t *testing.T) {
	p, out := convert(t, `
services:
  app: {image: alpine, oom_score_adj: -500, oom_kill_disable: true, mem_swappiness: 0, mem_limit: 64m}
  bad: {image: alpine, oom_score_adj: 2000, mem_swappiness: 101}
`, nil)
	for _, want := range []string{"oomScoreAdj = -500", "oomKillDisable = true", "memorySwappiness = 0"} {
		assert.Contains(t, out, want)
	}
	assert.ElementsMatch(t, []string{`services.bad.oom_score_adj "2000"`, `services.bad.mem_swappiness "101"`}, p.Warnings)
}

func TestConvert_PlatformAndRestartPolicy(t *testing.T) {
	p, out := convert(t, `
services:
  a: {image: alpine, platform: linux/arm64, domainname: corp.example, deploy: {restart_policy: {condition: on-failure, max_attempts: 3}}}
  b: {image: alpine, deploy: {restart_policy: {}}}
  c: {image: alpine, restart: unless-stopped, deploy: {restart_policy: {condition: none}}}
  d: {image: alpine, deploy: {restart_policy: {condition: none}}}
`, nil)
	section := func(name, next string) string {
		i := strings.Index(out, `["myapp-`+name+`-1"]`)
		j := len(out)
		if next != "" {
			j = strings.Index(out, `["myapp-`+next+`-1"]`)
		}
		return out[i:j]
	}
	a := section("a", "b")
	assert.Contains(t, a, `platform = "linux/arm64"`)
	assert.Contains(t, a, `domainname = "corp.example"`)
	assert.Contains(t, a, `restart = "on-failure"`)
	assert.Contains(t, section("b", "c"), `restart = "always"`, "any is the default condition")
	assert.Contains(t, section("c", "d"), `restart = "unless-stopped"`, "restart wins")
	assert.NotContains(t, section("d", ""), "restart =")
	assert.Equal(t, []string{"services.a.deploy.restart_policy.max_attempts"}, p.Warnings)
}

func TestConvert_TmpfsDNSOptionsUTS(t *testing.T) {
	p, out := convert(t, `
services:
  a: {image: alpine, tmpfs: ["/run:size=64m,mode=1777", /tmp], dns_opt: [ndots:2, use-vc], uts: host}
  b: {image: alpine, tmpfs: /cache}
`, nil)
	for _, want := range []string{
		`["/run"] = "size=64m,mode=1777"`, `["/tmp"] = ""`, `["/cache"] = ""`,
		`dnsOptions {`, `"ndots:2"`, `"use-vc"`, `utsMode = "host"`,
	} {
		assert.Contains(t, out, want)
	}
	assert.Empty(t, p.Warnings)
}

func TestConvert_LinksAndCgroups(t *testing.T) {
	p, out := convert(t, `
services:
  db: {image: postgres}
  app:
    image: alpine
    links: [db, "db:database", missing]
    external_links: [legacy, "other:cache"]
    cgroup: host
    device_cgroup_rules: ["c 1:3 mr"]
`, nil)
	for _, want := range []string{
		`["db"] = "myapp-db-1"`, `["database"] = "myapp-db-1"`, `["legacy"] = "legacy"`, `["cache"] = "other"`,
		`cgroupnsMode = "host"`, `"c 1:3 mr"`, `"docker_container.myapp-db-1"`,
	} {
		assert.Contains(t, out, want)
	}
	assert.Equal(t, 1, strings.Count(out, `"docker_container.myapp-db-1"`), "one dependency")
	assert.Equal(t, []string{"services.app.links missing is not a service in the project"}, p.Warnings)
}

func TestConvert_AnnotationsHooksLabelFile(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "app.labels"), []byte("team=core\ntier=web\n"), 0o644))
	main := filepath.Join(dir, "compose.yaml")
	require.NoError(t, os.WriteFile(main, []byte(`
services:
  app:
    image: alpine
    label_file: app.labels
    labels: {tier: api}
    annotations: [com.example.key=value]
    post_start:
      - command: ./init.sh --fast
        user: root
        environment: {MODE: warm}
    pre_stop:
      - {command: [sh, -c, "kill -TERM 1"], privileged: true, working_dir: /app}
      - {user: root}
`), 0o644))
	p, err := LoadFiles([]string{main}, Options{Project: "e"})
	require.NoError(t, err)
	out := Render(p, "picklr:/Config.pkl")
	for _, want := range []string{
		`["team"] = "core"`, `["tier"] = "api"`, `["com.example.key"] = "value"`,
		`postStart {`, `"./init.sh"`, `"--fast"`, `user = "root"`, `["MODE"] = "warm"`,
		`preStop {`, `"kill -TERM 1"`, `privileged = true`, `workingDir = "/app"`,
	} {
		assert.Contains(t, out, want)
	}
	assert.NotContains(t, out, `"web"`, "labels win over label_file")
	assert.Equal(t, []string{"services.app.pre_stop[1] without command"}, p.Warnings)
}

func TestConvert_PullPolicy(t *testing.T) {
	p, out := convert(t, `
services:
  a: {image: alpine, pull_policy: always}
  b: {image: alpine, pull_policy: never}
  c: {image: alpine, pull_policy: if_not_present}
  d: {image: alpine, pull_policy: daily}
  e: {build: ., pull_policy: build}
`, nil)
	assert.Contains(t, out, `pullPolicy = "always"`)
	assert.Contains(t, out, `pullPolicy = "never"`)
	assert.Equal(t, 2, strings.Count(out, "pullPolicy"))
	assert.Equal(t, []string{`services.d.pull_policy "daily"`}, p.Warnings)
}

func TestConvert_BlkioDevices(t *testing.T) {
	p, out := convert(t, `
services:
  app:
    image: alpine
    blkio_config:
      weight_device: [{path: /dev/sda, weight: 200}, {path: /dev/sdb, weight: 5}]
      device_read_bps: [{path: /dev/sda, rate: 12mb}]
      device_write_bps: [{path: /dev/sda, rate: 1024}]
      device_read_iops: [{path: /dev/sda, rate: 120}]
      device_write_iops: [{rate: 30}]
`, nil)
	for _, want := range []string{
		"blkioWeightDevice {", `["/dev/sda"] = 200`, "blkioDeviceReadBps {", `["/dev/sda"] = 12.mib`,
		`["/dev/sda"] = 1024.b`, "blkioDeviceReadIops {", `["/dev/sda"] = 120`,
	} {
		assert.Contains(t, out, want)
	}
	assert.NotContains(t, out, "blkioDeviceWriteIops")
	assert.ElementsMatch(t, []string{
		`services.app.blkio_config.weight_device /dev/sdb "5"`,
		`services.app.blkio_config.device_write_iops entry without a path`,
	}, p.Warnings)
}
