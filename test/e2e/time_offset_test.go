package e2e

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const timeOffsetConfig = `amends "picklr:/Config.pkl"
import "picklr:/time/Time.pkl"

resources {
  new Time.Offset { name = "expiry"; baseRfc3339 = "2030-01-31T10:00:00Z"; @OFFSET@ }
}

outputs {
  ["expiry"] = "ptr://time_offset/expiry/rfc3339"
  ["base"] = "ptr://time_offset/expiry/base_rfc3339"
}
`

// TestTimeOffset records an offset time; new offsets update it in place.
func TestTimeOffset(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir, strings.Replace(timeOffsetConfig, "@OFFSET@", "offsetDays = 1; offsetHours = -2", 1))
	out, err := run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)
	assert.Equal(t, "2030-02-01T08:00:00Z", mustRun(t, dir, "output", "--raw", "expiry"))
	assert.Equal(t, "2030-01-31T10:00:00Z", mustRun(t, dir, "output", "--raw", "base"))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes", out)

	writeConfig(t, dir, strings.Replace(timeOffsetConfig, "@OFFSET@", "offsetYears = 1", 1))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "time_offset.expiry will be updated in-place", out)
	out, err = run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)
	assert.Equal(t, "2031-01-31T10:00:00Z", mustRun(t, dir, "output", "--raw", "expiry"))
}
