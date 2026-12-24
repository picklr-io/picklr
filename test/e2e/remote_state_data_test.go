package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const networkConfig = `amends "picklr:/Config.pkl"
import "picklr:/null/Resource.pkl" as Null

resources {
  new Null.Resource { name = "vpc"; triggers { ["cidr"] = "10.0.0.0/16" } }
}

outputs {
  ["vpc_id"] = "ptr://null_resource/vpc/id"
  ["cidr"] = "10.0.0.0/16"
}
`

const appConfig = `amends "picklr:/Config.pkl"
import "picklr:/Backend.pkl"
import "picklr:/null/Resource.pkl" as Null
import "picklr:/picklr/RemoteState.pkl"

local network = new RemoteState.State {
  name = "network"
  backend = new Backend.Local { path = "../network/.picklr/state.pkl" }
  defaults { ["vpc_id"] = "vpc-not-yet" }
}

data { network }

resources {
  new Null.Resource { name = "app"; triggers { ["vpc"] = network.outputValue("vpc_id") } }
}

outputs { ["network_serial"] = network.output("serial") }
`

func TestRemoteStateData(t *testing.T) {
	root := t.TempDir()
	network, app := filepath.Join(root, "network"), filepath.Join(root, "app")
	require.NoError(t, os.MkdirAll(network, 0o755))
	require.NoError(t, os.MkdirAll(app, 0o755))
	mustRun(t, network, "init")
	writeConfig(t, network, networkConfig)
	mustRun(t, app, "init")
	writeConfig(t, app, appConfig)

	// Before the network is applied, the default stands in.
	out := mustRun(t, app, "plan")
	assert.Contains(t, out, `"vpc":"vpc-not-yet"`)

	mustRun(t, network, "apply", "--auto-approve")
	out = mustRun(t, app, "apply", "--auto-approve")
	assert.Contains(t, out, `"vpc":"null-vpc"`)
	assert.Contains(t, mustRun(t, app, "output", "network_serial"), "1")

	// The other state is only read: no lock is left and its serial stays.
	assert.NoFileExists(t, filepath.Join(network, ".picklr", "state.pkl.lock"))
	assert.Contains(t, mustRun(t, app, "plan"), "No changes")
	assert.Contains(t, mustRun(t, app, "state", "show", "picklr_remote_state.network"), "null-vpc")
}

func TestRemoteStateData_SensitiveOutputs(t *testing.T) {
	root := t.TempDir()
	network, app := filepath.Join(root, "network"), filepath.Join(root, "app")
	require.NoError(t, os.MkdirAll(network, 0o755))
	require.NoError(t, os.MkdirAll(app, 0o755))
	mustRun(t, network, "init")
	writeConfig(t, network, strings.Replace(networkConfig, `["cidr"] = "10.0.0.0/16"
}`, `["cidr"] = "10.0.0.0/16"
  ["db_password"] = "s3cret-pw"
}
sensitiveOutputs { "db_password" }`, 1))
	mustRun(t, network, "apply", "--auto-approve")
	mustRun(t, app, "init")
	cfg := strings.Replace(appConfig, `resources {`, `resources {
  new Null.Resource { name = "db-client"; triggers { ["password"] = network.outputValue("db_password") } }`, 1)
	cfg = strings.Replace(cfg, `outputs { ["network_serial"] = network.output("serial") }`, `outputs {
  ["network_serial"] = network.output("serial")
  ["pw"] = network.outputValue("db_password")
}`, 1)
	writeConfig(t, app, cfg)

	for _, args := range [][]string{{"plan"}, {"plan", "--json"}, {"apply", "--auto-approve"}, {"state", "show", "picklr_remote_state.network"}, {"state", "show", "null_resource.db-client"}, {"show", "--json"}, {"output"}} {
		out := mustRun(t, app, args...)
		assert.NotContains(t, out, "s3cret-pw", "picklr %v", args)
	}
	assert.Contains(t, mustRun(t, app, "state", "show", "picklr_remote_state.network"), "null-vpc", "other outputs show")
	assert.Equal(t, "s3cret-pw", strings.TrimSpace(mustRun(t, app, "output", "pw")), "asking for an output by name prints it")
}

// TestRemoteStateExample applies examples/remote-state in order.
func TestRemoteStateExample(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"network", "app"} {
		src, err := os.ReadFile(filepath.Join("..", "..", "examples", "remote-state", name, "main.pkl"))
		require.NoError(t, err)
		dir := filepath.Join(root, name)
		require.NoError(t, os.MkdirAll(dir, 0o755))
		mustRun(t, dir, "init")
		writeConfig(t, dir, strings.ReplaceAll(string(src), `"../../../pkg/schemas/`, `"picklr:/`))
	}
	network, app := filepath.Join(root, "network"), filepath.Join(root, "app")

	assert.Contains(t, mustRun(t, app, "plan"), "subnet-pending")
	mustRun(t, network, "apply", "--auto-approve")
	out := mustRun(t, app, "apply", "--auto-approve")
	assert.NotContains(t, out, "change-me")
	assert.Contains(t, mustRun(t, app, "state", "show", "null_resource.app-server"), "null-private-subnet")
	assert.Equal(t, "null-vpc", strings.TrimSpace(mustRun(t, app, "output", "network_vpc")))
}
