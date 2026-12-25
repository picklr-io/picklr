package e2e

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const pullPolicyConfig = `amends "picklr:/Config.pkl"

docker {
  containers {
    ["picklr-e2e-pull-local"] {
      image = "picklr-e2e-pull:local"
      command { "sleep"; "300" }
      pullPolicy = "never"
    }
    ["picklr-e2e-pull-always"] {
      image = "alpine:3.20"
      command { "sleep"; "300" }
      pullPolicy = "always"
    }
  }
}
`

const pullNeverMissingConfig = `amends "picklr:/Config.pkl"

docker {
  containers {
    ["picklr-e2e-pull-missing"] {
      image = "picklr-e2e-pull:absent"
      command { "sleep"; "300" }
      pullPolicy = "never"
    }
  }
}
`

// TestContainerPullPolicy checks that "never" uses a local-only image and
// fails for a missing one, that "always" pulls, and that changing the policy
// updates in place.
func TestContainerPullPolicy(t *testing.T) {
	requireAlpine(t)
	cleanup := func() {
		_ = exec.Command("docker", "rm", "-f", "picklr-e2e-pull-local", "picklr-e2e-pull-always", "picklr-e2e-pull-missing").Run()
		_ = exec.Command("docker", "rmi", "picklr-e2e-pull:local").Run()
	}
	cleanup()
	t.Cleanup(cleanup)
	require.NoError(t, exec.Command("docker", "tag", "alpine:3.20", "picklr-e2e-pull:local").Run())

	dir := t.TempDir()
	writeConfig(t, dir, pullPolicyConfig)
	out, err := run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)
	for _, name := range []string{"picklr-e2e-pull-local", "picklr-e2e-pull-always"} {
		_, ok := dockerInspect(t, "container", name, "{{.Id}}")
		assert.True(t, ok, name)
	}

	writeConfig(t, dir, strings.Replace(pullPolicyConfig, `pullPolicy = "always"`, `pullPolicy = "missing"`, 1))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "will be updated in-place", out)

	missing := t.TempDir()
	writeConfig(t, missing, pullNeverMissingConfig)
	out, err = run(t, missing, "apply", "--auto-approve")
	require.Error(t, err)
	assert.Contains(t, out, `isn't present and pullPolicy is "never"`)
}
