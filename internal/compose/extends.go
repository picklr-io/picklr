package compose

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// docLoader reads and interpolates another compose file named by extends,
// caching it.
type docLoader struct {
	lookup  func(string) (string, bool)
	missing map[string]bool
	cache   map[string]map[string]any
}

func (l *docLoader) load(path string) (map[string]any, error) {
	abs, _ := filepath.Abs(path)
	if doc, ok := l.cache[abs]; ok {
		return doc, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	doc, err := parseDoc(data, l.lookup, l.missing)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	l.cache[abs] = doc
	return doc, nil
}

// resolveExtends replaces each service's extends with the service it
// extends merged under it, as Compose does. dir is the directory of the file
// holding doc; extends files are relative to it.
func (l *docLoader) resolveExtends(doc map[string]any, dir string) error {
	services := asMap(doc["services"])
	for _, name := range sortedKeys(services) {
		svc, err := l.resolveService(services, name, dir, nil)
		if err != nil {
			return err
		}
		services[name] = svc
	}
	return nil
}

func (l *docLoader) resolveService(services map[string]any, name, dir string, stack []string) (map[string]any, error) {
	key := filepath.Join(dir, "#"+name)
	for _, s := range stack {
		if s == key {
			return nil, fmt.Errorf("services.%s: extends loops (%s)", name, strings.Join(append(stack, key), " -> "))
		}
	}
	stack = append(stack, key)
	svc := asMap(services[name])
	if svc == nil {
		return nil, fmt.Errorf("services.%s: no such service to extend", name)
	}
	ext, ok := svc["extends"]
	if !ok {
		return svc, nil
	}
	var baseName, file string
	if m := asMap(ext); m != nil {
		baseName, file = str(m["service"]), str(m["file"])
	} else {
		baseName = str(ext)
	}
	if baseName == "" {
		return nil, fmt.Errorf("services.%s: extends has no service", name)
	}
	baseServices, baseDir := services, dir
	if file != "" {
		path := file
		if !filepath.IsAbs(path) {
			path = filepath.Join(dir, file)
		}
		other, err := l.load(path)
		if err != nil {
			return nil, fmt.Errorf("services.%s: extends: %w", name, err)
		}
		baseServices, baseDir = asMap(other["services"]), filepath.Dir(path)
	}
	base, err := l.resolveService(baseServices, baseName, baseDir, stack)
	if err != nil {
		return nil, err
	}
	own := map[string]any{}
	for k, v := range svc {
		if k != "extends" {
			own[k] = v
		}
	}
	return mergeService(base, own), nil
}
