package random

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
)

// BytesConfig is a random_bytes's configuration.
type BytesConfig struct {
	Length   int               `json:"length"`
	Triggers map[string]string `json:"triggers"`
}

// BytesState records the bytes as standard base64 and hex.
type BytesState struct {
	Base64 string `json:"base64"`
	Hex    string `json:"hex"`
}

func generateBytes(config []byte) (any, error) {
	var c BytesConfig
	if err := json.Unmarshal(config, &c); err != nil {
		return nil, fmt.Errorf("failed to unmarshal config: %w", err)
	}
	if c.Length < 1 {
		return nil, fmt.Errorf("length must be at least 1")
	}
	b := make([]byte, c.Length)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	return BytesState{Base64: base64.StdEncoding.EncodeToString(b), Hex: hex.EncodeToString(b)}, nil
}
