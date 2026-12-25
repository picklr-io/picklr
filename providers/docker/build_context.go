package docker

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/moby/patternmatcher"
	"github.com/moby/patternmatcher/ignorefile"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
)

// dockerignorePatterns reads the build context's .dockerignore, as the
// docker CLI does before sending the context.
func dockerignorePatterns(contextDir string) ([]string, error) {
	f, err := os.Open(filepath.Join(contextDir, ".dockerignore"))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	defer f.Close()
	return ignorefile.ReadAll(f)
}

// contextHash returns a SHA-256 over the files a build sends to the daemon:
// every file of contextDir that .dockerignore keeps, by relative path, mode
// and content. File times don't count, so a fresh checkout doesn't rebuild.
func contextHash(contextDir string) (string, error) {
	patterns, err := dockerignorePatterns(contextDir)
	if err != nil {
		return "", fmt.Errorf("reading .dockerignore: %w", err)
	}
	pm, err := patternmatcher.New(patterns)
	if err != nil {
		return "", fmt.Errorf("parsing .dockerignore: %w", err)
	}
	var files []string
	err = filepath.WalkDir(contextDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(contextDir, path)
		if err != nil || rel == "." {
			return err
		}
		rel = filepath.ToSlash(rel)
		excluded, err := pm.MatchesOrParentMatches(rel)
		if err != nil {
			return err
		}
		if excluded {
			// Exception patterns (!x) can re-include files below an
			// excluded directory, so only skip it when there are none.
			if d.IsDir() && !pm.Exclusions() {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.IsDir() {
			files = append(files, rel)
		}
		return nil
	})
	if err != nil {
		return "", fmt.Errorf("reading build context: %w", err)
	}
	sort.Strings(files)
	h := sha256.New()
	for _, rel := range files {
		path := filepath.Join(contextDir, filepath.FromSlash(rel))
		info, err := os.Lstat(path)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(h, "%s\x00%o\x00", rel, info.Mode())
		switch {
		case info.Mode()&fs.ModeSymlink != 0:
			target, err := os.Readlink(path)
			if err != nil {
				return "", err
			}
			io.WriteString(h, target)
		case info.Mode().IsRegular():
			f, err := os.Open(path)
			if err != nil {
				return "", err
			}
			_, err = io.Copy(h, f)
			f.Close()
			if err != nil {
				return "", err
			}
		}
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// parsePlatform parses "os/arch[/variant]", e.g. "linux/arm64/v8".
func parsePlatform(s string) (ocispec.Platform, error) {
	parts := strings.Split(s, "/")
	if len(parts) < 2 || len(parts) > 3 || parts[0] == "" || parts[1] == "" {
		return ocispec.Platform{}, fmt.Errorf("invalid platform %q: want os/arch[/variant]", s)
	}
	p := ocispec.Platform{OS: parts[0], Architecture: parts[1]}
	if len(parts) == 3 {
		p.Variant = parts[2]
	}
	return p, nil
}

// contextChanged reports whether a built image's context no longer matches
// the hash state recorded. State without a hash (built before hashes were
// recorded, or pulled) never counts as changed.
func contextChanged(priorState, desiredConfig []byte) (bool, error) {
	var prior ImageState
	var desired ImageConfig
	if json.Unmarshal(priorState, &prior) != nil || json.Unmarshal(desiredConfig, &desired) != nil {
		return false, nil
	}
	if prior.ContextHash == "" || desired.BuildContext == "" {
		return false, nil
	}
	hash, err := contextHash(desired.BuildContext)
	if err != nil {
		return false, fmt.Errorf("docker_image %s: %w", desired.Name, err)
	}
	return hash != prior.ContextHash, nil
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// AlwaysPlan makes the engine plan docker_image resources even when their
// configuration is unchanged, so a change to the build context's files
// rebuilds the image, and docker_tag resources, so a source that now names
// another image is tagged again.
func (p *Provider) AlwaysPlan(resourceType string) bool {
	return resourceType == "docker_image" || resourceType == "docker_tag"
}

// buildHosts turns extra build hosts (hostname to address) into Docker's
// sorted "host:address" entries.
func buildHosts(hosts map[string]string) []string {
	out := make([]string, 0, len(hosts))
	for h, addr := range hosts {
		out = append(out, h+":"+addr)
	}
	sort.Strings(out)
	if len(out) == 0 {
		return nil
	}
	return out
}
