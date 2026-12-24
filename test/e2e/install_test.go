package e2e

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// pluginDownloads serves the example plugin as a raw executable, a .tar.gz
// and a .zip, under /<os>/<arch>/.
func pluginDownloads(t *testing.T) (*httptest.Server, map[string]string) {
	t.Helper()
	exe := "picklr-provider-file" + filepath.Ext(picklrBin)
	bin, err := os.ReadFile(filepath.Join(pluginDir, exe))
	require.NoError(t, err)

	var tgz bytes.Buffer
	gz := gzip.NewWriter(&tgz)
	tw := tar.NewWriter(gz)
	require.NoError(t, tw.WriteHeader(&tar.Header{Name: "README.md", Mode: 0o644, Size: 2, Typeflag: tar.TypeReg}))
	_, _ = tw.Write([]byte("hi"))
	require.NoError(t, tw.WriteHeader(&tar.Header{Name: "dist/" + exe, Mode: 0o755, Size: int64(len(bin)), Typeflag: tar.TypeReg}))
	_, _ = tw.Write(bin)
	require.NoError(t, tw.Close())
	require.NoError(t, gz.Close())

	var zipped bytes.Buffer
	zw := zip.NewWriter(&zipped)
	w, err := zw.Create(exe)
	require.NoError(t, err)
	_, _ = w.Write(bin)
	require.NoError(t, zw.Close())

	files := map[string][]byte{"plugin": bin, "plugin.tar.gz": tgz.Bytes(), "plugin.zip": zipped.Bytes()}
	sums := map[string]string{}
	for name, data := range files {
		s := sha256.Sum256(data)
		sums[name] = hex.EncodeToString(s[:])
	}
	prefix := "/" + runtime.GOOS + "/" + runtime.GOARCH + "/"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, ok := files[strings.TrimPrefix(r.URL.Path, prefix)]
		if !ok || !strings.HasPrefix(r.URL.Path, prefix) {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(data)
	}))
	t.Cleanup(srv.Close)
	return srv, sums
}

// requiredFileConfig is the example plugin's configuration, importing its
// schema from the plugin, with a requiredProviders entry for it.
func requiredFileConfig(source, checksum string) string {
	checksums := ""
	if checksum != "" {
		checksums = fmt.Sprintf("checksums { [%q] = %q }", runtime.GOOS+"_"+runtime.GOARCH, checksum)
	}
	return fmt.Sprintf(`amends "picklr:/Config.pkl"
import "picklr:/plugins/file.pkl" as File

requiredProviders {
  ["file"] { source = %q; %s }
}

providers { ["file"] { ["root"] = "out" } }

resources {
  new File.File { name = "greeting"; path = "greeting.txt"; content = "installed\n" }
}
`, source, checksums)
}

// init installs the required plugin (here from a .tar.gz), so a fresh
// project can plan with the plugin's schema; providers install keeps it.
func TestProvidersInstall(t *testing.T) {
	srv, sums := pluginDownloads(t)
	dir := t.TempDir()
	writeConfig(t, dir, requiredFileConfig(srv.URL+"/{os}/{arch}/plugin.tar.gz", sums["plugin.tar.gz"]))

	out := mustRun(t, dir, "init")
	assert.Contains(t, out, "file: installed from "+srv.URL+"/"+runtime.GOOS+"/"+runtime.GOARCH+"/plugin.tar.gz (checksum verified)")
	installed := filepath.Join(dir, ".picklr", "plugins", "picklr-provider-file"+filepath.Ext(picklrBin))
	_, err := os.Stat(installed)
	require.NoError(t, err)
	lock, err := os.ReadFile(filepath.Join(dir, ".picklr", "providers.lock"))
	require.NoError(t, err)
	assert.Contains(t, string(lock), sums["plugin"], "the lock records the executable's checksum")

	assert.Contains(t, mustRun(t, dir, "apply", "--auto-approve"), "1 added")
	data, err := os.ReadFile(filepath.Join(dir, "out", "greeting.txt"))
	require.NoError(t, err)
	assert.Equal(t, "installed\n", string(data))

	assert.Contains(t, mustRun(t, dir, "providers", "install"), "file: already installed")
	js := mustRun(t, dir, "providers", "install", "--json")
	assert.Contains(t, js, `"installed": false`)

	// A download that doesn't match is refused and leaves the plugin alone.
	writeConfig(t, dir, requiredFileConfig(srv.URL+"/{os}/{arch}/plugin.tar.gz", strings.Repeat("0", 64)))
	out, err = run(t, dir, "providers", "install", "--upgrade")
	require.Error(t, err)
	assert.Contains(t, out, "but requiredProviders expects "+strings.Repeat("0", 64))
	got, err := os.ReadFile(installed)
	require.NoError(t, err)
	s := sha256.Sum256(got)
	assert.Equal(t, sums["plugin"], hex.EncodeToString(s[:]))

	out, err = run(t, dir, "providers", "install", "nope")
	require.Error(t, err)
	assert.Contains(t, out, "no requiredProviders entry for nope")
	mustRun(t, dir, "destroy", "--auto-approve")
}

// Raw executables and zip archives install too, from URLs or relative
// paths; without a checksum the install says what to add.
func TestProvidersInstallSources(t *testing.T) {
	srv, sums := pluginDownloads(t)

	dir := t.TempDir()
	writeConfig(t, dir, requiredFileConfig(srv.URL+"/{os}/{arch}/plugin.zip", ""))
	out := mustRun(t, dir, "providers", "install")
	assert.Contains(t, out, "has no checksum for "+runtime.GOOS+"_"+runtime.GOARCH)
	assert.Contains(t, out, sums["plugin.zip"], "it prints the archive's checksum to add")
	mustRun(t, dir, "validate")

	dir = t.TempDir()
	exe := "picklr-provider-file" + filepath.Ext(picklrBin)
	bin, err := os.ReadFile(filepath.Join(pluginDir, exe))
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "vendor"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "vendor", "plugin"), bin, 0o644))
	writeConfig(t, dir, requiredFileConfig("vendor/plugin", sums["plugin"]))
	assert.Contains(t, mustRun(t, dir, "providers", "install"), "checksum verified")
	mustRun(t, dir, "validate")

	dir = t.TempDir()
	writeConfig(t, dir, requiredFileConfig(srv.URL+"/{os}/{arch}/missing", ""))
	out, err = run(t, dir, "providers", "install")
	require.Error(t, err)
	assert.Contains(t, out, "HTTP 404")
	_, err = os.Stat(filepath.Join(dir, ".picklr", "plugins", exe))
	assert.True(t, os.IsNotExist(err), "a failed install leaves nothing")
}

// A required provider that isn't installed gets an error saying to install
// it, whether the configuration imports the plugin's schema or its own copy.
func TestRequiredProviderMissing(t *testing.T) {
	srv, sums := pluginDownloads(t)
	source := srv.URL + "/{os}/{arch}/plugin"

	dir := t.TempDir()
	writeConfig(t, dir, requiredFileConfig(source, sums["plugin"]))
	out, err := run(t, dir, "plan")
	require.Error(t, err)
	assert.Contains(t, out, "provider file isn't installed: run 'picklr providers install'")

	dir = t.TempDir()
	copyPluginExample(t, dir)
	main, err := os.ReadFile(filepath.Join(dir, "main.pkl"))
	require.NoError(t, err)
	config := strings.Replace(string(main), "providers {", fmt.Sprintf("requiredProviders { [\"file\"] { source = %q } }\n\nproviders {", source), 1)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "main.pkl"), []byte(config), 0o644))
	out, err = run(t, dir, "plan") // no init, which would install it
	require.Error(t, err)
	assert.Contains(t, out, "provider file isn't installed")

	// Installed, then changed under the lock: the error offers --upgrade.
	mustRun(t, dir, "providers", "install")
	assert.Contains(t, mustRun(t, dir, "plan"), "Create:  2")
	lockPath := filepath.Join(dir, ".picklr", "providers.lock")
	lock, err := os.ReadFile(lockPath)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(lockPath, []byte(strings.ReplaceAll(string(lock), sums["plugin"], strings.Repeat("1", 64))), 0o644))
	out, err = run(t, dir, "plan")
	require.Error(t, err)
	assert.Contains(t, out, "picklr providers install --upgrade file")
	mustRun(t, dir, "providers", "install", "--upgrade")
	mustRun(t, dir, "plan")
}
