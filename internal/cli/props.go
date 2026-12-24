package cli

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

var (
	propFlags     map[string]string
	propFiles     []string
	externalProps map[string]string
)

// propEnvPrefix marks environment variables that set external properties:
// PICKLR_PROP_password=... sets prop:password, keeping secrets off the
// command line.
const propEnvPrefix = "PICKLR_PROP_"

// loadExternalProps combines PICKLR_PROP_<key> environment variables,
// --prop-file files (in order) and -D flags, each winning over the ones
// before, into the external properties every evaluation of the
// configuration receives.
func loadExternalProps() error {
	props := map[string]string{}
	for _, kv := range os.Environ() {
		name, value, ok := strings.Cut(kv, "=")
		if !ok || !strings.HasPrefix(name, propEnvPrefix) || len(name) == len(propEnvPrefix) {
			continue
		}
		props[strings.TrimPrefix(name, propEnvPrefix)] = value
	}
	for _, path := range propFiles {
		file, err := readPropFile(path)
		if err != nil {
			return fmt.Errorf("reading --prop-file %s: %w", path, err)
		}
		for k, v := range file {
			props[k] = v
		}
	}
	for k, v := range propFlags {
		props[k] = v
	}
	if len(props) == 0 {
		props = nil
	}
	externalProps = props
	return nil
}

// readPropFile reads a JSON object (values that aren't strings are written
// as JSON) or key=value lines, where blank lines and lines starting with #
// are skipped.
func readPropFile(path string) (map[string]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	props := map[string]string{}
	if trimmed := bytes.TrimSpace(data); len(trimmed) > 0 && trimmed[0] == '{' {
		var obj map[string]any
		if err := json.Unmarshal(trimmed, &obj); err != nil {
			return nil, fmt.Errorf("invalid JSON: %w", err)
		}
		for k, v := range obj {
			if s, ok := v.(string); ok {
				props[k] = s
				continue
			}
			b, err := json.Marshal(v)
			if err != nil {
				return nil, err
			}
			props[k] = string(b)
		}
		return props, nil
	}
	scanner := bufio.NewScanner(bytes.NewReader(data))
	for n := 1; scanner.Scan(); n++ {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok || strings.TrimSpace(key) == "" {
			return nil, fmt.Errorf("line %d: expected key=value", n)
		}
		props[strings.TrimSpace(key)] = strings.TrimSpace(value)
	}
	return props, scanner.Err()
}
