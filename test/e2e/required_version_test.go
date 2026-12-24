package e2e

import (
	"bytes"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestRequiredVersion checks that a configuration's requiredVersion stops
// a Picklr outside it from planning, applying or touching state.
func TestRequiredVersion(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "picklr")
	build := exec.Command("go", "build", "-o", bin,
		"-ldflags", "-X github.com/picklr-io/picklr/internal/cli.Version=0.39.0",
		"github.com/picklr-io/picklr/cmd/picklr")
	built, err := build.CombinedOutput()
	require.NoError(t, err, string(built))
	runV := func(dir string, args ...string) (string, error) {
		cmd := exec.Command(bin, append([]string{"--no-color"}, args...)...)
		cmd.Dir = dir
		var buf bytes.Buffer
		cmd.Stdout, cmd.Stderr = &buf, &buf
		err := cmd.Run()
		return buf.String(), err
	}
	config := func(constraint string) string {
		return `amends "picklr:/Config.pkl"

import "picklr:/null/Resource.pkl" as Null

requiredVersion = "` + constraint + `"

resources { new Null.Resource { name = "a" } }
`
	}

	dir := t.TempDir()
	mustRun(t, dir, "init")
	writeConfig(t, dir, config(">= 0.39.0, < 1.0.0"))
	out, err := runV(dir, "apply", "--auto-approve")
	require.NoError(t, err, out)

	writeConfig(t, dir, config(">= 0.40.0"))
	for _, args := range [][]string{
		{"validate"}, {"plan"}, {"apply", "--auto-approve"}, {"destroy", "--auto-approve"},
		{"state", "list"}, {"refresh"},
	} {
		out, err := runV(dir, args...)
		require.Error(t, err, "%v:\n%s", args, out)
		assert.Contains(t, out, "this configuration requires Picklr >= 0.40.0, but this is Picklr 0.39.0", "%v", args)
	}
	// State is untouched.
	writeConfig(t, dir, config("~> 0.39"))
	out, err = runV(dir, "state", "list")
	require.NoError(t, err, out)
	assert.Contains(t, out, "null_resource.a")

	// Development builds skip the check.
	writeConfig(t, dir, config(">= 99.0.0"))
	mustRun(t, dir, "plan")
}
