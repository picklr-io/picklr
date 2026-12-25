package archive

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type tarEntry struct {
	body string
	mode int64
}

func tarGzEntries(t *testing.T, path string) (map[string]tarEntry, []string) {
	t.Helper()
	f, err := os.Open(path)
	require.NoError(t, err)
	defer f.Close()
	gz, err := gzip.NewReader(f)
	require.NoError(t, err)
	assert.Empty(t, gz.Name)
	assert.True(t, gz.ModTime.IsZero() || gz.ModTime.Unix() == 0, gz.ModTime)
	tr := tar.NewReader(gz)
	out := map[string]tarEntry{}
	var order []string
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		require.NoError(t, err)
		b, err := io.ReadAll(tr)
		require.NoError(t, err)
		assert.Equal(t, modified, hdr.ModTime.UTC(), hdr.Name)
		assert.Zero(t, hdr.Uid)
		assert.Empty(t, hdr.Uname)
		out[hdr.Name] = tarEntry{string(b), hdr.Mode}
		order = append(order, hdr.Name)
	}
	return out, order
}

func TestArchiveBuildsDeterministicTarGz(t *testing.T) {
	dir := t.TempDir()
	run := filepath.Join(dir, "run.sh")
	require.NoError(t, os.WriteFile(run, []byte("#!/bin/sh\n"), 0o755))
	out := filepath.Join(dir, "site.tar.gz")
	cfg := map[string]any{
		"outputPath": out,
		"type":       "tar.gz",
		"sources":    map[string]string{"b/index.html": "<h1>hi</h1>", "a.txt": "a"},
		"files":      map[string]string{"bin/run.sh": run},
	}
	p := New()
	st, _ := apply(t, p, cfg)
	assert.Equal(t, 3, st.Entries)
	first, err := os.ReadFile(out)
	require.NoError(t, err)

	entries, order := tarGzEntries(t, out)
	assert.Equal(t, []string{"a.txt", "b/index.html", "bin/run.sh"}, order)
	assert.Equal(t, tarEntry{"<h1>hi</h1>", 0o644}, entries["b/index.html"])
	assert.Equal(t, int64(0o755), entries["bin/run.sh"].mode)

	// The same entries give the same bytes.
	require.NoError(t, os.Remove(out))
	st2, _ := apply(t, p, cfg)
	second, err := os.ReadFile(out)
	require.NoError(t, err)
	assert.Equal(t, first, second)
	assert.Equal(t, st.OutputSHA256, st2.OutputSHA256)

	// The type is a setting: changing it replaces the archive.
	prior, _ := json.Marshal(cfg)
	cfg["type"] = "zip"
	desired, _ := json.Marshal(cfg)
	stJSON, _ := json.Marshal(st)
	resp, err := p.Plan(context.Background(), &pb.PlanRequest{Type: "archive_file", PriorInputsJson: prior, PriorStateJson: stJSON, DesiredConfigJson: desired})
	require.NoError(t, err)
	assert.Equal(t, pb.PlanResponse_REPLACE, resp.Action)
	assert.Contains(t, resp.RequiresReplace, "type")
}

func TestArchiveUnknownType(t *testing.T) {
	in, _ := json.Marshal(map[string]any{"outputPath": filepath.Join(t.TempDir(), "x"), "type": "rar", "sources": map[string]string{"a": "b"}})
	_, err := New().Apply(context.Background(), &pb.ApplyRequest{Type: "archive_file", DesiredConfigJson: in})
	assert.ErrorContains(t, err, `unknown archive type "rar"`)
}
