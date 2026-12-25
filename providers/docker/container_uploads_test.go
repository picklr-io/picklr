package docker

import (
	"archive/tar"
	"encoding/base64"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUploadArchive(t *testing.T) {
	src := filepath.Join(t.TempDir(), "run.sh")
	require.NoError(t, os.WriteFile(src, []byte("#!/bin/sh\necho hi\n"), 0o600))

	buf, err := uploadArchive([]Upload{
		{Path: "/etc/app/app.conf", Content: "workers = 2\n"},
		{Path: "/bin/blob", ContentBase64: base64.StdEncoding.EncodeToString([]byte{0, 1, 2})},
		{Path: "/usr/local/bin/run.sh", Source: src, Mode: 0o755},
	})
	require.NoError(t, err)

	type entry struct {
		mode int64
		data string
	}
	got := map[string]entry{}
	tr := tar.NewReader(buf)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		require.NoError(t, err)
		b, err := io.ReadAll(tr)
		require.NoError(t, err)
		got[hdr.Name] = entry{hdr.Mode, string(b)}
	}
	assert.Equal(t, map[string]entry{
		"etc/app/app.conf":     {0o644, "workers = 2\n"},
		"bin/blob":             {0o644, "\x00\x01\x02"},
		"usr/local/bin/run.sh": {0o755, "#!/bin/sh\necho hi\n"},
	}, got)

	_, err = uploadArchive([]Upload{{Path: "relative"}})
	assert.ErrorContains(t, err, "must be absolute")
	_, err = uploadArchive([]Upload{{Path: "/x", Source: filepath.Join(t.TempDir(), "missing")}})
	assert.ErrorContains(t, err, "upload /x")
}
