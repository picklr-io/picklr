package e2e

import (
	"os"
	"path/filepath"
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
