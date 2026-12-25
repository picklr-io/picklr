package random

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
)

// IDConfig is a random_id's configuration.
type IDConfig struct {
	ByteLength int               `json:"byteLength"`
	Prefix     string            `json:"prefix"`
	Triggers   map[string]string `json:"triggers"`
}

// IDState records the bytes in each encoding, with the prefix.
type IDState struct {
	Hex    string `json:"hex"`
	B64URL string `json:"b64_url"`
	B64Std string `json:"b64_std"`
	Dec    string `json:"dec"`
}

func generateID(config []byte) (any, error) {
	var c IDConfig
	if err := json.Unmarshal(config, &c); err != nil {
		return nil, fmt.Errorf("failed to unmarshal config: %w", err)
	}
	if c.ByteLength < 1 {
		return nil, fmt.Errorf("byteLength must be at least 1")
	}
	b := make([]byte, c.ByteLength)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	return IDState{
		Hex:    c.Prefix + hex.EncodeToString(b),
		B64URL: c.Prefix + base64.RawURLEncoding.EncodeToString(b),
		B64Std: c.Prefix + base64.StdEncoding.EncodeToString(b),
		Dec:    c.Prefix + new(big.Int).SetBytes(b).String(),
	}, nil
}

// IntegerConfig is a random_integer's configuration.
type IntegerConfig struct {
	Min      int64             `json:"min"`
	Max      int64             `json:"max"`
	Triggers map[string]string `json:"triggers"`
}

// IntegerState records the number.
type IntegerState struct {
	Result int64 `json:"result"`
}

func generateInteger(config []byte) (any, error) {
	var c IntegerConfig
	if err := json.Unmarshal(config, &c); err != nil {
		return nil, fmt.Errorf("failed to unmarshal config: %w", err)
	}
	if c.Max < c.Min {
		return nil, fmt.Errorf("max %d is less than min %d", c.Max, c.Min)
	}
	span := new(big.Int).Sub(big.NewInt(c.Max), big.NewInt(c.Min))
	span.Add(span, big.NewInt(1))
	v, err := rand.Int(rand.Reader, span)
	if err != nil {
		return nil, err
	}
	v.Add(v, big.NewInt(c.Min))
	return IntegerState{Result: v.Int64()}, nil
}
