package provider

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/picklr-io/picklr/internal/ir"
	"github.com/picklr-io/picklr/pkg/plugin"
)

// maxPluginDownload bounds a plugin download (or the executable inside an
// archive).
const maxPluginDownload = 512 << 20

// Platform is the key requiredProviders checksums use for this machine,
// e.g. "linux_amd64".
func Platform() string { return runtime.GOOS + "_" + runtime.GOARCH }

// InstallResult says what Install did for one provider.
type InstallResult struct {
	Name string `json:"name"`
	// Source is the requiredProviders source with {os} and {arch} filled in.
	Source string `json:"source"`
	Path   string `json:"path"`
	// SHA256 is the installed executable's checksum, as the lock records it.
	SHA256 string `json:"sha256"`
	// DownloadSHA256 is the checksum of what was downloaded (the archive,
	// for one), as requiredProviders checksums give it.
	DownloadSHA256 string `json:"download_sha256,omitempty"`
	// Installed is false when the plugin was already installed.
	Installed bool `json:"installed"`
	// Verified says the download matched the configured checksum; false
	// means the configuration has none for this platform.
	Verified bool `json:"verified"`
}

// InstalledPath is where Install puts the plugin for provider name in the
// project directory dir.
func InstalledPath(dir, name string) string {
	return filepath.Join(dir, ".picklr", "plugins", plugin.ExecutableName(name))
}

// Install puts the plugin for provider name, as req describes, into the
// project directory dir's .picklr/plugins and records it in the lock file.
// An installed plugin is kept (and checked against the lock) unless
// upgrade is set.
func Install(ctx context.Context, dir, name string, req *ir.RequiredProvider, upgrade bool) (*InstallResult, error) {
	for _, b := range Builtin() {
		if b == name {
			return nil, fmt.Errorf("provider %s is compiled in; it needs no plugin", name)
		}
	}
	source := strings.NewReplacer("{os}", runtime.GOOS, "{arch}", runtime.GOARCH).Replace(req.Source)
	res := &InstallResult{Name: name, Source: source, Path: InstalledPath(dir, name)}

	if _, err := os.Stat(res.Path); err == nil && !upgrade {
		if _, err := checkLock(dir, name, res.Path); err != nil {
			return nil, fmt.Errorf("%w (or run 'picklr providers install --upgrade %s' to download it again)", err, name)
		}
		sum, err := FileSHA256(res.Path)
		if err != nil {
			return nil, err
		}
		res.SHA256 = sum
		return res, nil
	}

	data, err := fetch(ctx, dir, source)
	if err != nil {
		return nil, fmt.Errorf("downloading provider plugin %s from %s: %w", name, source, err)
	}
	sum := sha256.Sum256(data)
	got := hex.EncodeToString(sum[:])
	res.DownloadSHA256 = got
	if want, ok := req.Checksums[Platform()]; ok {
		if !strings.EqualFold(want, got) {
			return nil, fmt.Errorf("provider plugin %s from %s has sha256 %s, but requiredProviders expects %s for %s",
				name, source, got, want, Platform())
		}
		res.Verified = true
	}
	exe, err := extractPlugin(source, name, data)
	if err != nil {
		return nil, fmt.Errorf("provider plugin %s from %s: %w", name, source, err)
	}
	if err := writeExecutable(res.Path, exe); err != nil {
		return nil, err
	}

	exeSum := sha256.Sum256(exe)
	res.SHA256 = hex.EncodeToString(exeSum[:])
	res.Installed = true
	lock, err := ReadLock(dir)
	if err != nil {
		return nil, err
	}
	lock.Providers[name] = LockedPlugin{SHA256: res.SHA256, Path: res.Path}
	if err := WriteLock(dir, lock); err != nil {
		return nil, err
	}
	return res, nil
}

// fetch reads source: an http(s) or file URL, or a path relative to dir.
func fetch(ctx context.Context, dir, source string) ([]byte, error) {
	u, err := url.Parse(source)
	if err == nil && (u.Scheme == "http" || u.Scheme == "https") {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, source, nil)
		if err != nil {
			return nil, err
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("HTTP %s", resp.Status)
		}
		return readLimited(resp.Body)
	}
	p := source
	if err == nil && u.Scheme == "file" {
		p = u.Path
	} else if err == nil && u.Scheme != "" && len(u.Scheme) > 1 {
		return nil, fmt.Errorf("unsupported source scheme %q (use https:, http:, file: or a path)", u.Scheme)
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(dir, p)
	}
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return readLimited(f)
}

func readLimited(r io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxPluginDownload+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxPluginDownload {
		return nil, fmt.Errorf("larger than %d MiB", maxPluginDownload>>20)
	}
	return data, nil
}

// extractPlugin returns the plugin executable: data itself, or the file
// named like the plugin inside a .tar.gz, .tgz or .zip archive.
func extractPlugin(source, name string, data []byte) ([]byte, error) {
	base := strings.ToLower(source)
	if u, err := url.Parse(source); err == nil && u.Path != "" {
		base = strings.ToLower(path.Base(u.Path))
	}
	exe := plugin.ExecutableName(name)
	switch {
	case strings.HasSuffix(base, ".tar.gz"), strings.HasSuffix(base, ".tgz"):
		gz, err := gzip.NewReader(bytes.NewReader(data))
		if err != nil {
			return nil, fmt.Errorf("reading archive: %w", err)
		}
		tr := tar.NewReader(gz)
		for {
			h, err := tr.Next()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				return nil, fmt.Errorf("reading archive: %w", err)
			}
			if h.Typeflag == tar.TypeReg && path.Base(h.Name) == exe {
				return readLimited(tr)
			}
		}
		return nil, fmt.Errorf("the archive holds no %s", exe)
	case strings.HasSuffix(base, ".zip"):
		zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			return nil, fmt.Errorf("reading archive: %w", err)
		}
		for _, f := range zr.File {
			if !f.FileInfo().IsDir() && path.Base(f.Name) == exe {
				rc, err := f.Open()
				if err != nil {
					return nil, err
				}
				defer rc.Close()
				return readLimited(rc)
			}
		}
		return nil, fmt.Errorf("the archive holds no %s", exe)
	}
	return data, nil
}

// writeExecutable writes data to path through a temporary file, so a
// failed install never leaves half a plugin.
func writeExecutable(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".install-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o755); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
