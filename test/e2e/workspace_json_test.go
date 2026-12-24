package e2e

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestWorkspaceJSON checks workspace list/show --json, including what
// selected the current workspace.
func TestWorkspaceJSON(t *testing.T) {
	dir := t.TempDir()
	mustRun(t, dir, "init")

	type list struct {
		Workspaces []string `json:"workspaces"`
		Current    string   `json:"current"`
		SelectedBy string   `json:"selected_by"`
	}
	type show struct {
		Name       string `json:"name"`
		SelectedBy string `json:"selected_by"`
	}

	var l list
	require.NoError(t, json.Unmarshal([]byte(mustRun(t, dir, "workspace", "list", "--json")), &l))
	assert.Equal(t, list{[]string{"default"}, "default", "default"}, l)

	mustRun(t, dir, "workspace", "new", "staging")
	require.NoError(t, json.Unmarshal([]byte(mustRun(t, dir, "workspace", "list", "--json")), &l))
	assert.ElementsMatch(t, []string{"default", "staging"}, l.Workspaces)
	assert.Equal(t, "staging", l.Current)
	assert.Equal(t, "file", l.SelectedBy)

	var s show
	require.NoError(t, json.Unmarshal([]byte(mustRun(t, dir, "workspace", "show", "--json")), &s))
	assert.Equal(t, show{"staging", "file"}, s)

	out, err := runEnv(t, dir, []string{"PICKLR_WORKSPACE=default"}, "workspace", "show", "--json")
	require.NoError(t, err, out)
	require.NoError(t, json.Unmarshal([]byte(out), &s), out)
	assert.Equal(t, show{"default", "env"}, s)
}
