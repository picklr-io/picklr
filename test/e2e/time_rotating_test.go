package e2e

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const timeRotatingConfig = `amends "picklr:/Config.pkl"
import "picklr:/time/Time.pkl"
import "picklr:/random/Random.pkl"

resources {
  new Time.Rotating { name = "monthly"; @ROTATION@ }
  new Random.RandomPassword {
    name = "db"
    lifecycle { replaceTriggeredBy { "time_rotating.monthly" } }
  }
}
`

// TestTimeRotating replaces a rotating time, and the password triggered by
// it, once its rotation time has passed, and not before.
func TestTimeRotating(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir, strings.ReplaceAll(timeRotatingConfig, "@ROTATION@", "rotationDays = 30"))
	out, err := run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes", out)

	// A rotation time already past: the next plan rotates both.
	writeConfig(t, dir, strings.ReplaceAll(timeRotatingConfig, "@ROTATION@", `rotationRfc3339 = "2020-01-01T00:00:00Z"`))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "time_rotating.monthly will be updated in-place", out)
	out, err = run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "time_rotating.monthly will be replaced", out)
	assert.Contains(t, out, "random_password.db will be replaced", out)
	out, err = run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)

	out, err = run(t, dir, "destroy", "--auto-approve")
	require.NoError(t, err, out)
}
