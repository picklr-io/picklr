package aws

import (
	"bytes"
	"encoding/json"
	"os"
)

// strictDecodeEnv makes the provider reject desired-config keys that the Go
// config struct doesn't know. The schema emits snake_case keys; a struct whose
// json tags drift from them silently drops settings, so tests turn this on.
const strictDecodeEnv = "PICKLR_STRICT_DECODE"

// decodeDesired unmarshals a resource's desired configuration.
func decodeDesired(data []byte, v any) error {
	if os.Getenv(strictDecodeEnv) == "" {
		return json.Unmarshal(data, v)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

// remarshal converts a decoded JSON value into an SDK struct by round-tripping
// it through JSON.
func remarshal(in, out any) error {
	data, err := json.Marshal(in)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, out)
}
