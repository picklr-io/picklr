package e2e

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const blkioDevicesConfig = `amends "picklr:/Config.pkl"

docker {
  containers {
    ["picklr-e2e-blkio"] {
      image = "alpine:3.20"
      command { "sleep"; "300" }
      blkioDeviceReadBps { ["DEVICE"] = 1.mib }
      blkioDeviceWriteIops { ["DEVICE"] = 100 }
    }
  }
}
`

// hostBlockDevice returns a whole-disk block device of the Docker host (this
// machine), or "" when there is none.
func hostBlockDevice() string {
	entries, err := os.ReadDir("/sys/block")
	if err != nil {
		return ""
	}
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, "loop") || strings.HasPrefix(name, "ram") || strings.HasPrefix(name, "zram") {
			continue
		}
		if _, err := os.Stat("/dev/" + name); err == nil {
			return "/dev/" + name
		}
	}
	return ""
}

// TestContainerBlkioDevices checks per-device throttles, a clean refreshed
// plan and a replacement when one changes. Docker drops limits the kernel
// can't apply, so they may read back empty.
func TestContainerBlkioDevices(t *testing.T) {
	requireAlpine(t)
	device := hostBlockDevice()
	if device == "" {
		t.Skip("no block device on the Docker host")
	}
	cleanup := func() { _ = exec.Command("docker", "rm", "-f", "picklr-e2e-blkio").Run() }
	cleanup()
	t.Cleanup(cleanup)

	config := strings.ReplaceAll(blkioDevicesConfig, "DEVICE", device)
	dir := t.TempDir()
	writeConfig(t, dir, config)
	out, err := run(t, dir, "apply", "--auto-approve")
	require.NoError(t, err, out)

	got, ok := dockerInspect(t, "container", "picklr-e2e-blkio", "{{.HostConfig.BlkioDeviceReadBps}} {{.HostConfig.BlkioDeviceWriteIOps}}")
	require.True(t, ok)
	assert.Contains(t, []string{"[" + device + ":1048576] [" + device + ":100]", "[] []"}, strings.TrimSpace(got))

	out, err = run(t, dir, "plan", "--refresh")
	require.NoError(t, err, out)
	assert.Contains(t, out, "No changes")

	writeConfig(t, dir, strings.Replace(config, "1.mib", "2.mib", 1))
	out = mustRun(t, dir, "plan")
	assert.Contains(t, out, "will be replaced")
}
