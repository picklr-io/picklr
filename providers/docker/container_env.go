package docker

import (
	"encoding/json"
	"fmt"
	"strconv"
)

// scalarMap is a map of strings that also accepts numbers and booleans, so
// an environment variable can be set from a reference to a numeric
// attribute (a published port) and receive its text.
type scalarMap map[string]string

func (m *scalarMap) UnmarshalJSON(b []byte) error {
	var raw map[string]any
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	out := make(scalarMap, len(raw))
	for k, v := range raw {
		switch v := v.(type) {
		case string:
			out[k] = v
		case nil:
			out[k] = ""
		case float64:
			out[k] = strconv.FormatFloat(v, 'f', -1, 64)
		case bool:
			out[k] = strconv.FormatBool(v)
		default:
			return fmt.Errorf("%s: want a string, got %T", k, v)
		}
	}
	*m = out
	return nil
}
