package e2e

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// --log-level debug logs the lock, state reads and writes and every
// provider call; an unknown level is an error.
func TestDebugLogging(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")
	writeConfig(t, dir, fmt.Sprintf(nullConfig, "1"))

	out := mustRun(t, dir, "--log-level", "debug", "apply", "--auto-approve")
	for _, want := range []string{
		`msg="state lock taken"`,
		`msg="state read" serial=0`,
		`msg="provider call" provider=null rpc=Plan type=null_resource action=CREATE resource=db`,
		`msg="provider call" provider=null rpc=Apply type=null_resource resource=app`,
		`msg="state written" serial=1 resources=2`,
		`msg="state lock released"`,
	} {
		assert.Contains(t, out, want)
	}

	out = mustRun(t, dir, "apply", "--auto-approve")
	assert.NotContains(t, out, "level=DEBUG", "info is the default")

	out, err := run(t, dir, "--log-level", "verbose", "plan")
	require.Error(t, err)
	assert.Contains(t, out, `unknown log level "verbose"`)
}
