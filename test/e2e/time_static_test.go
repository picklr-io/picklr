package e2e

import (
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const timeStaticConfig = `amends "picklr:/Config.pkl"
import "picklr:/time/Time.pkl"

resources {
  new Time.Static { name = "created"; triggers { ["release"] = "@R@" } }
  new Time.Static { name = "fixed"; rfc3339 = "2030-01-02T03:04:05+01:00" }
}

outputs {
  ["created"] = "ptr://time_static/created/rfc3339"
  ["fixed_year"] = "ptr://time_static/fixed/year"
  ["fixed"] = "ptr://time_static/fixed/rfc3339"
}
`

// TestTimeStatic records a time once and keeps it until a trigger changes.
func TestTimeStatic(t *testing.T) {
	dir := t.TempDir()
	writeConfig(t, dir, strings.ReplaceAll(timeStaticConfig, "@R@", "1"))
	out, err := run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)
	created := mustRun(t, dir, "output", "--raw", "created")
	assert.Regexp(t, regexp.MustCompile(`^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ$`), created)
	assert.Equal(t, "2030-01-02T02:04:05Z", mustRun(t, dir, "output", "--raw", "fixed"))
	assert.Equal(t, "2030", mustRun(t, dir, "output", "--raw", "fixed_year"))

	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "No changes", out)

	writeConfig(t, dir, strings.ReplaceAll(timeStaticConfig, "@R@", "2"))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "time_static.created will be replaced", out)
	assert.NotContains(t, out, "time_static.fixed will be", out)

	out, err = run(t, dir, "destroy", "--auto-approve")
	require.NoError(t, err, out)
}
