package archive

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"sort"
	"testing"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func apply(t *testing.T, p *Provider, cfg map[string]any) (FileState, []byte) {
	t.Helper()
	in, err := json.Marshal(cfg)
	require.NoError(t, err)
	resp, err := p.Apply(context.Background(), &pb.ApplyRequest{Type: "archive_file", DesiredConfigJson: in})
	require.NoError(t, err)
	var st FileState
	require.NoError(t, json.Unmarshal(resp.NewStateJson, &st))
	return st, resp.NewStateJson
}

func zipEntries(t *testing.T, path string) map[string]string {
	t.Helper()
	r, err := zip.OpenReader(path)
	require.NoError(t, err)
	defer r.Close()
	out := map[string]string{}
	for _, f := range r.File {
		rc, err := f.Open()
		require.NoError(t, err)
		b, err := io.ReadAll(rc)
		require.NoError(t, err)
		rc.Close()
		out[f.Name] = string(b)
	}
	return out
}

func TestArchiveBuildsDeterministicZip(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	require.NoError(t, os.MkdirAll(filepath.Join(src, "lib"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(src, "node_modules", "x"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(src, "index.js"), []byte("main"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(src, "lib", "util.js"), []byte("util"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(src, "lib", "util.test.js"), []byte("test"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(src, "node_modules", "x", "x.js"), []byte("dep"), 0o644))
	run := filepath.Join(dir, "run.sh")
	require.NoError(t, os.WriteFile(run, []byte("#!/bin/sh\n"), 0o755))

	out := filepath.Join(dir, "out", "fn.zip")
	cfg := map[string]any{
		"outputPath": out,
		"sources":    map[string]any{"config.json": "{}"},
		"files":      map[string]any{"bin/run.sh": run},
		"sourceDir":  src,
		"excludes":   []any{"node_modules", "*.test.js"},
	}
	p := New()
	st, _ := apply(t, p, cfg)
	assert.Equal(t, map[string]string{
		"config.json": "{}",
		"bin/run.sh":  "#!/bin/sh\n",
		"index.js":    "main",
		"lib/util.js": "util",
	}, zipEntries(t, out))
	assert.Equal(t, 4, st.Entries)
	assert.Len(t, st.OutputSHA256, 64)
	assert.NotEmpty(t, st.OutputBase64SHA256)

	r, err := zip.OpenReader(out)
	require.NoError(t, err)
	names := []string{}
	for _, f := range r.File {
		names = append(names, f.Name)
		if f.Name == "bin/run.sh" {
			assert.Equal(t, os.FileMode(0o755), f.Mode().Perm())
		}
	}
	r.Close()
	assert.True(t, sort.StringsAreSorted(names))

	first, _ := os.ReadFile(out)
	st2, _ := apply(t, p, cfg)
	second, _ := os.ReadFile(out)
	assert.True(t, bytes.Equal(first, second), "same sources, same bytes")
	assert.Equal(t, st.OutputSHA256, st2.OutputSHA256)
}

func TestArchivePlanReplacesOnSourceChange(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "handler.py")
	require.NoError(t, os.WriteFile(file, []byte("v1"), 0o644))
	cfg := map[string]any{"outputPath": filepath.Join(dir, "fn.zip"), "files": map[string]any{"handler.py": file}}
	p := New()
	_, state := apply(t, p, cfg)
	in, _ := json.Marshal(cfg)
	plan := func() *pb.PlanResponse {
		resp, err := p.Plan(context.Background(), &pb.PlanRequest{Type: "archive_file", DesiredConfigJson: in, PriorInputsJson: in, PriorStateJson: state})
		require.NoError(t, err)
		return resp
	}
	assert.Equal(t, pb.PlanResponse_NOOP, plan().Action)
	require.NoError(t, os.WriteFile(file, []byte("v2"), 0o644))
	resp := plan()
	assert.Equal(t, pb.PlanResponse_REPLACE, resp.Action)
	assert.Equal(t, []string{"files"}, resp.RequiresReplace)
	assert.True(t, p.AlwaysPlan("archive_file"))
}

func TestArchiveReadAndDelete(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "a.zip")
	p := New()
	_, state := apply(t, p, map[string]any{"outputPath": out, "sources": map[string]any{"a": "b"}})
	read := func() bool {
		resp, err := p.Read(context.Background(), &pb.ReadRequest{Type: "archive_file", CurrentStateJson: state})
		require.NoError(t, err)
		return resp.Exists
	}
	assert.True(t, read())
	require.NoError(t, os.WriteFile(out, []byte("edited"), 0o644))
	assert.False(t, read(), "edited archive is rewritten")
	_, err := p.Delete(context.Background(), &pb.DeleteRequest{Type: "archive_file", CurrentStateJson: state})
	require.NoError(t, err)
	_, err = os.Stat(out)
	assert.True(t, os.IsNotExist(err))
	assert.False(t, read())
	_, err = p.Delete(context.Background(), &pb.DeleteRequest{Type: "archive_file", CurrentStateJson: state})
	assert.NoError(t, err, "already gone")
}

func TestArchiveErrors(t *testing.T) {
	_, err := FileConfig{OutputPath: "x.zip"}.entries()
	assert.ErrorContains(t, err, "no files")
	_, err = FileConfig{Sources: map[string]string{"../evil": "x"}}.entries()
	assert.ErrorContains(t, err, "inside the archive")
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "a"), nil, 0o644))
	_, err = FileConfig{Sources: map[string]string{"a": "x"}, SourceDir: dir}.entries()
	assert.ErrorContains(t, err, "given twice")
}
