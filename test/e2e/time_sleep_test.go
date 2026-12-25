package e2e

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const timeSleepConfig = `amends "picklr:/Config.pkl"
import "picklr:/time/Time.pkl"
import "picklr:/null/Resource.pkl" as Null

resources {
  new Time.Sleep { name = "settle"; createDuration = 2.s; destroyDuration = 1.s }
  new Null.Resource { name = "after"; dependsOn { "time_sleep.settle" } }
}
`

// TestTimeSleep waits between dependent creates and before destroying.
func TestTimeSleep(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir, timeSleepConfig)
	start := time.Now()
	out, err := run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)
	assert.GreaterOrEqual(t, time.Since(start), 2*time.Second)
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes", out)

	start = time.Now()
	out, err = run(t, dir, "destroy", "--auto-approve")
	require.NoError(t, err, out)
	assert.GreaterOrEqual(t, time.Since(start), time.Second)
}
