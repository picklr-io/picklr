// Package changes compares a resource's recorded inputs with its desired
// configuration, for providers deciding between an update and a replacement.
package changes

import (
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
)

// Keys returns, sorted, the top-level attributes whose values differ between
// the prior inputs and the desired configuration (both JSON objects). An
// attribute that is absent on one side and null on the other is unchanged.
func Keys(priorJSON, desiredJSON []byte) ([]string, error) {
	prior, err := decode(priorJSON)
	if err != nil {
		return nil, fmt.Errorf("decoding prior inputs: %w", err)
	}
	desired, err := decode(desiredJSON)
	if err != nil {
		return nil, fmt.Errorf("decoding desired config: %w", err)
	}

	var keys []string
	for k, v := range desired {
		if !reflect.DeepEqual(prior[k], v) {
			keys = append(keys, k)
		}
	}
	for k, v := range prior {
		if _, ok := desired[k]; !ok && v != nil {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	return keys, nil
}

// Outside returns the keys that are not in allowed, preserving order.
func Outside(keys []string, allowed map[string]bool) []string {
	var out []string
	for _, k := range keys {
		if !allowed[k] {
			out = append(out, k)
		}
	}
	return out
}

func decode(data []byte) (map[string]any, error) {
	m := map[string]any{}
	if len(data) == 0 {
		return m, nil
	}
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, err
	}
	return m, nil
}
