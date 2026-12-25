package e2e

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const containerLinksConfig = `amends "picklr:/Config.pkl"

docker {
  containers {
    ["picklr-e2e-link-db"] {
      image = "alpine:3.20"
      command { "sleep"; "300" }
    }
    ["picklr-e2e-link-app"] {
      image = "alpine:3.20"
      command { "sleep"; "300" }
      links { ["database"] = "ptr://docker_container/picklr-e2e-link-db/name" }
      cgroupnsMode = "private"
      deviceCgroupRules { "c 1:3 mr" }
    }
  }
}
`

// TestContainerLinks checks a legacy link (ordered after the linked
// container through its ptr:// reference), the cgroup namespace and device
// cgroup rules, and that a refreshed plan is clean.
func TestContainerLinks(t *testing.T) {
	requireAlpine(t)
	cleanup := func() {
		_ = exec.Command("docker", "rm", "-f", "picklr-e2e-link-app", "picklr-e2e-link-db").Run()
	}
	cleanup()
	t.Cleanup(cleanup)

	dir := t.TempDir()
	writeConfig(t, dir, containerLinksConfig)
	out, err := run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)

	got, ok := dockerInspect(t, "container", "picklr-e2e-link-app", "{{.HostConfig.CgroupnsMode}} {{.HostConfig.DeviceCgroupRules}} {{.HostConfig.Links}}")
	require.True(t, ok)
	assert.Equal(t, "private [c 1:3 mr] [/picklr-e2e-link-db:/picklr-e2e-link-app/database]", strings.TrimSpace(got))

	hosts, err := exec.Command("docker", "exec", "picklr-e2e-link-app", "cat", "/etc/hosts").Output()
	require.NoError(t, err)
	assert.Contains(t, string(hosts), "database")

	out, err = run(t, dir, "plan", "--refresh")
	require.NoError(t, err, out)
	assert.Contains(t, out, "No changes")

	writeConfig(t, dir, strings.Replace(containerLinksConfig, `cgroupnsMode = "private"`, `cgroupnsMode = "host"`, 1))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "will be replaced")
}
