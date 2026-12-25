package archive

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/md5"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// FileConfig is an archive_file's configuration.
type FileConfig struct {
	OutputPath string            `json:"outputPath"`
	Type       string            `json:"type"`
	Sources    map[string]string `json:"sources"`
	Files      map[string]string `json:"files"`
	SourceDir  string            `json:"sourceDir"`
	Excludes   []string          `json:"excludes"`
	Triggers   map[string]string `json:"triggers"`
}

// FileState records the archive that was written.
type FileState struct {
	OutputPath         string `json:"output_path"`
	OutputSHA256       string `json:"output_sha256"`
	OutputBase64SHA256 string `json:"output_base64sha256"`
	OutputMD5          string `json:"output_md5"`
	OutputSize         int    `json:"output_size"`
	SourcesHash        string `json:"sources_hash"`
	Entries            int    `json:"entries"`
}

// entry is one file in the archive.
type entry struct {
	data []byte
	mode fs.FileMode
}

// modified is the timestamp every entry gets, so the same sources always
// give the same bytes.
var modified = time.Date(1980, 1, 1, 0, 0, 0, 0, time.UTC)

// entries collects the archive's files by name, from inline sources, named
// files and the source directory.
func (c FileConfig) entries() (map[string]entry, error) {
	out := map[string]entry{}
	add := func(name string, e entry) error {
		name = path.Clean(filepath.ToSlash(name))
		if name == "." || strings.HasPrefix(name, "../") || path.IsAbs(name) {
			return fmt.Errorf("archive entry name %q must be a relative path inside the archive", name)
		}
		if _, dup := out[name]; dup {
			return fmt.Errorf("archive entry %q is given twice", name)
		}
		out[name] = e
		return nil
	}
	for name, content := range c.Sources {
		if err := add(name, entry{data: []byte(content), mode: 0o644}); err != nil {
			return nil, err
		}
	}
	for name, file := range c.Files {
		e, err := readEntry(file)
		if err != nil {
			return nil, err
		}
		if err := add(name, e); err != nil {
			return nil, err
		}
	}
	if c.SourceDir != "" {
		err := filepath.WalkDir(c.SourceDir, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(c.SourceDir, p)
			if err != nil || rel == "." {
				return err
			}
			rel = filepath.ToSlash(rel)
			if excluded(rel, c.Excludes) {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if d.IsDir() {
				return nil
			}
			if !d.Type().IsRegular() {
				return fmt.Errorf("%s is not a regular file", p)
			}
			e, err := readEntry(p)
			if err != nil {
				return err
			}
			return add(rel, e)
		})
		if err != nil {
			return nil, fmt.Errorf("sourceDir: %w", err)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("the archive has no files: set sources, files or sourceDir")
	}
	return out, nil
}

// sourceAttributes lists the configured attributes the entries come from.
func (c FileConfig) sourceAttributes() []string {
	var attrs []string
	if c.Sources != nil {
		attrs = append(attrs, "sources")
	}
	if c.Files != nil {
		attrs = append(attrs, "files")
	}
	if c.SourceDir != "" {
		attrs = append(attrs, "sourceDir")
	}
	return attrs
}

// excluded reports whether a path relative to the source directory matches
// an exclude pattern, either whole or by any leading directory.
func excluded(rel string, patterns []string) bool {
	for _, pat := range patterns {
		pat = strings.TrimSuffix(filepath.ToSlash(pat), "/")
		if ok, _ := path.Match(pat, rel); ok {
			return true
		}
		if ok, _ := path.Match(pat, path.Base(rel)); ok && !strings.Contains(pat, "/") {
			return true
		}
	}
	return false
}

func readEntry(file string) (entry, error) {
	info, err := os.Stat(file)
	if err != nil {
		return entry{}, err
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return entry{}, err
	}
	mode := fs.FileMode(0o644)
	if info.Mode().Perm()&0o111 != 0 {
		mode = 0o755
	}
	return entry{data: data, mode: mode}, nil
}

func sortedNames(entries map[string]entry) []string {
	names := make([]string, 0, len(entries))
	for name := range entries {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// sourcesHash identifies the archive's contents: names, modes and bytes.
func sourcesHash(entries map[string]entry) string {
	h := sha256.New()
	for _, name := range sortedNames(entries) {
		e := entries[name]
		fmt.Fprintf(h, "%s\x00%o\x00%d\x00", name, e.mode, len(e.data))
		h.Write(e.data)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// build writes the entries as an archive of the given type ("zip", the
// default, or "tar.gz").
func build(kind string, entries map[string]entry) ([]byte, error) {
	switch kind {
	case "", "zip":
		return buildZip(entries)
	case "tar.gz":
		return buildTarGz(entries)
	}
	return nil, fmt.Errorf("unknown archive type %q (want zip or tar.gz)", kind)
}

// buildTarGz writes the entries into a gzipped tar, in name order with
// fixed timestamps, no owners and no gzip name or time, so the same
// entries always give the same bytes.
func buildTarGz(entries map[string]entry) ([]byte, error) {
	var buf bytes.Buffer
	gz, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if err != nil {
		return nil, err
	}
	tw := tar.NewWriter(gz)
	for _, name := range sortedNames(entries) {
		e := entries[name]
		hdr := &tar.Header{
			Typeflag: tar.TypeReg,
			Name:     name,
			Mode:     int64(e.mode),
			Size:     int64(len(e.data)),
			ModTime:  modified,
			Format:   tar.FormatPAX,
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return nil, err
		}
		if _, err := tw.Write(e.data); err != nil {
			return nil, err
		}
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	if err := gz.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// buildZip writes the entries into a zip, in name order with fixed
// timestamps.
func buildZip(entries map[string]entry) ([]byte, error) {
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, name := range sortedNames(entries) {
		e := entries[name]
		hdr := &zip.FileHeader{Name: name, Method: zip.Deflate, Modified: modified}
		hdr.SetMode(e.mode)
		f, err := w.CreateHeader(hdr)
		if err != nil {
			return nil, err
		}
		if _, err := f.Write(e.data); err != nil {
			return nil, err
		}
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// describe records an archive's checksums.
func describe(outputPath, hash string, n int, data []byte) FileState {
	sum := sha256.Sum256(data)
	md := md5.Sum(data)
	return FileState{
		OutputPath:         outputPath,
		OutputSHA256:       hex.EncodeToString(sum[:]),
		OutputBase64SHA256: base64.StdEncoding.EncodeToString(sum[:]),
		OutputMD5:          hex.EncodeToString(md[:]),
		OutputSize:         len(data),
		SourcesHash:        hash,
		Entries:            n,
	}
}

// writeAtomic writes data to path through a temporary file in its directory.
func writeAtomic(p string, data []byte) error {
	dir := filepath.Dir(p)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".picklr-archive-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), p)
}
