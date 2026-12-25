// Package decode turns JSON or YAML text into JSON-compatible values for
// data sources' `decoded` attributes.
package decode

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"go.yaml.in/yaml/v3"
)

// Formats are the values a `decode` setting takes.
var Formats = []string{"json", "yaml"}

// Decode parses data as format ("json" or "yaml"). YAML must hold one
// document whose mapping keys are strings, so the result marshals as JSON.
func Decode(format string, data []byte) (any, error) {
	switch format {
	case "json":
		dec := json.NewDecoder(bytes.NewReader(data))
		dec.UseNumber()
		var v any
		if err := dec.Decode(&v); err != nil {
			return nil, fmt.Errorf("decoding JSON: %w", err)
		}
		if _, err := dec.Token(); err != io.EOF {
			return nil, fmt.Errorf("decoding JSON: more than one value")
		}
		return v, nil
	case "yaml":
		dec := yaml.NewDecoder(bytes.NewReader(data))
		var v any
		if err := dec.Decode(&v); err != nil {
			if errors.Is(err, io.EOF) {
				return nil, nil
			}
			return nil, fmt.Errorf("decoding YAML: %w", err)
		}
		var extra any
		if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("decoding YAML: more than one document")
		}
		return jsonCompatible(v, "")
	}
	return nil, fmt.Errorf("unknown decode format %q (want json or yaml)", format)
}

// jsonCompatible converts YAML's maps with non-string key types into
// string-keyed ones, refusing keys that aren't strings.
func jsonCompatible(v any, path string) (any, error) {
	switch t := v.(type) {
	case map[string]any:
		for k, e := range t {
			c, err := jsonCompatible(e, path+"."+k)
			if err != nil {
				return nil, err
			}
			t[k] = c
		}
		return t, nil
	case map[any]any:
		out := make(map[string]any, len(t))
		for k, e := range t {
			s, ok := k.(string)
			if !ok {
				return nil, fmt.Errorf("decoding YAML: key %v at %q is not a string", k, path)
			}
			c, err := jsonCompatible(e, path+"."+s)
			if err != nil {
				return nil, err
			}
			out[s] = c
		}
		return out, nil
	case []any:
		for i, e := range t {
			c, err := jsonCompatible(e, fmt.Sprintf("%s[%d]", path, i))
			if err != nil {
				return nil, err
			}
			t[i] = c
		}
		return t, nil
	}
	return v, nil
}
