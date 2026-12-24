package cli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoadExternalProps(t *testing.T) {
	dir := t.TempDir()
	lines := filepath.Join(dir, "prod.props")
	require.NoError(t, os.WriteFile(lines, []byte("# settings\nenv = prod\n\nregion=eu-west-1\nurl=https://x/?a=b\n"), 0o644))
	js := filepath.Join(dir, "over.json")
	require.NoError(t, os.WriteFile(js, []byte(`{"region": "us-east-2", "count": 3, "on": true}`), 0o644))

	t.Cleanup(func() { propFiles, propFlags, externalProps = nil, nil, nil })
	propFiles = []string{lines, js}
	propFlags = map[string]string{"env": "staging"}
	require.NoError(t, loadExternalProps())
	assert.Equal(t, map[string]string{
		"env": "staging", "region": "us-east-2", "url": "https://x/?a=b", "count": "3", "on": "true",
	}, externalProps)

	propFiles, propFlags = nil, nil
	require.NoError(t, loadExternalProps())
	assert.Nil(t, externalProps)

	bad := filepath.Join(dir, "bad.props")
	require.NoError(t, os.WriteFile(bad, []byte("env=prod\njust words\n"), 0o644))
	propFiles = []string{bad}
	assert.ErrorContains(t, loadExternalProps(), "line 2: expected key=value")
	propFiles = []string{filepath.Join(dir, "missing")}
	assert.Error(t, loadExternalProps())
	require.NoError(t, os.WriteFile(bad, []byte("{nope"), 0o644))
	propFiles = []string{bad}
	assert.ErrorContains(t, loadExternalProps(), "invalid JSON")
}

func TestLoadExternalPropsEnv(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "p.props")
	require.NoError(t, os.WriteFile(file, []byte("region=from-file\n"), 0o644))
	t.Setenv("PICKLR_PROP_password", "s3cret=with=equals")
	t.Setenv("PICKLR_PROP_region", "from-env")
	t.Setenv("PICKLR_PROP_env", "from-env")
	t.Setenv("PICKLR_PROP_", "ignored")
	t.Cleanup(func() { propFiles, propFlags, externalProps = nil, nil, nil })

	propFiles = []string{file}
	propFlags = map[string]string{"env": "from-flag"}
	require.NoError(t, loadExternalProps())
	assert.Equal(t, "s3cret=with=equals", externalProps["password"])
	assert.Equal(t, "from-file", externalProps["region"], "files win over the environment")
	assert.Equal(t, "from-flag", externalProps["env"], "-D wins over everything")
	_, empty := externalProps[""]
	assert.False(t, empty)
}
