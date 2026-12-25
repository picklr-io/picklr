package compose

import (
	"os"
	"path/filepath"
	"strings"
)

// serviceEnv builds a service's environment as Compose does: env_file
// entries in order (paths relative to the project directory; long syntax
// with required), then environment. An entry without a value takes the
// variable from the shell (or .env); an unset one is left out.
func (p *Project) serviceEnv(svc string, m map[string]any) Mapping {
	env := Mapping{}
	for _, e := range envFiles(m["env_file"]) {
		path := e.path
		if !filepath.IsAbs(path) {
			path = filepath.Join(p.dir, path)
		}
		if _, err := os.Stat(path); err != nil {
			if e.required {
				p.warn("services.%s.env_file %s could not be read", svc, e.path)
			}
			continue
		}
		vars, err := LoadDotEnv(path)
		if err != nil {
			p.warn("services.%s.env_file %s could not be read", svc, e.path)
			continue
		}
		for k, v := range vars {
			env[k] = v
		}
	}
	setVar := func(k string, v any, hasValue bool) {
		if hasValue {
			env[k] = str(v)
			return
		}
		if p.lookup != nil {
			if val, ok := p.lookup(k); ok {
				env[k] = val
				return
			}
		}
		delete(env, k)
		p.warn("services.%s.environment %s takes its value from the shell, where it isn't set; it was left out", svc, k)
	}
	switch t := m["environment"].(type) {
	case map[string]any:
		for _, k := range sortedKeys(t) {
			setVar(k, t[k], t[k] != nil)
		}
	case []any:
		for _, e := range t {
			k, v, ok := strings.Cut(str(e), "=")
			setVar(k, v, ok)
		}
	}
	return env
}

type envFile struct {
	path     string
	required bool
}

// envFiles reads env_file: a path, a list of paths, or a list of
// {path, required} entries.
func envFiles(v any) []envFile {
	var out []envFile
	add := func(e any) {
		if m := asMap(e); m != nil {
			required := true
			if r, ok := m["required"]; ok {
				required = isTrue(r)
			}
			out = append(out, envFile{str(m["path"]), required})
			return
		}
		out = append(out, envFile{str(e), true})
	}
	if l, ok := v.([]any); ok {
		for _, e := range l {
			add(e)
		}
	} else if v != nil {
		add(v)
	}
	return out
}
