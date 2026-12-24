package e2e

import (
	"os/exec"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestDataSources_Docker reads an image, a network and a volume made
// outside Picklr and uses what they found.
func TestDataSources_Docker(t *testing.T) {
	if !dockerAvailable() {
		t.Skip("no Docker daemon available")
	}
	cleanup := func() {
		_ = exec.Command("docker", "network", "rm", "picklr-data-net").Run()
		_ = exec.Command("docker", "volume", "rm", "picklr-data-vol").Run()
	}
	cleanup()
	t.Cleanup(cleanup)
	for _, args := range [][]string{
		{"pull", "alpine:3.20"},
		{"network", "create", "--subnet", "172.29.0.0/24", "--label", "team=data", "picklr-data-net"},
		{"volume", "create", "--label", "team=data", "picklr-data-vol"},
	} {
		out, err := exec.Command("docker", args...).CombinedOutput()
		require.NoError(t, err, string(out))
	}
	imageID, err := exec.Command("docker", "image", "inspect", "--format", "{{.Id}}", "alpine:3.20").Output()
	require.NoError(t, err)

	dir := t.TempDir()
	mustRun(t, dir, "init")
	writeConfig(t, dir, `amends "picklr:/Config.pkl"
import "picklr:/docker/Data.pkl"
import "picklr:/null/Resource.pkl" as Null

local img = new Data.Image { name = "alpine"; image = "alpine:3.20" }
local net = new Data.Network { name = "net"; network = "picklr-data-net" }
local vol = new Data.Volume { name = "vol"; volume = "picklr-data-vol" }
data { img; net; vol }
resources {
  new Null.Resource {
    name = "uses"
    triggers {
      ["image"] = img.output("id")
      ["subnet"] = net.output("subnets[0]")
      ["team"] = vol.output("labels.team")
    }
  }
}
outputs {
  ["image"] = img.output("id")
  ["subnet"] = net.output("subnets[0]")
  ["gateway"] = net.output("gateways[0]")
  ["mountpoint"] = vol.output("mountpoint")
}
`)
	mustRun(t, dir, "apply", "--auto-approve")
	out := mustRun(t, dir, "output", "--json")
	assert.Contains(t, out, string(imageID[:len(imageID)-1]))
	assert.Contains(t, out, `"subnet": "172.29.0.0/24"`)
	assert.Contains(t, out, `"gateway": "172.29.0.1"`)
	assert.Contains(t, out, "picklr-data-vol")
	out = mustRun(t, dir, "state", "show", "null_resource.uses")
	assert.Contains(t, out, `"team":"data"`)
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes")

	// A missing object is an error.
	writeConfig(t, dir, `amends "picklr:/Config.pkl"
import "picklr:/docker/Data.pkl"

data { new Data.Network { name = "gone"; network = "picklr-data-missing" } }
`)
	out, err = run(t, dir, "plan")
	require.Error(t, err)
	assert.Contains(t, out, "network picklr-data-missing")
}
