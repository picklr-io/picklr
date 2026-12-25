package random

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"math/big"
)

// UUIDState records a random_uuid.
type UUIDState struct {
	Result string `json:"result"`
}

func generateUUID(config []byte) (any, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return nil, err
	}
	b[6] = b[6]&0x0f | 0x40 // version 4
	b[8] = b[8]&0x3f | 0x80 // RFC 4122 variant
	return UUIDState{Result: fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])}, nil
}

// ShuffleConfig is a random_shuffle's configuration.
type ShuffleConfig struct {
	Input       []string          `json:"input"`
	ResultCount *int              `json:"resultCount"`
	Triggers    map[string]string `json:"triggers"`
}

// ShuffleState records the shuffled list.
type ShuffleState struct {
	Result []string `json:"result"`
}

func generateShuffle(config []byte) (any, error) {
	var c ShuffleConfig
	if err := json.Unmarshal(config, &c); err != nil {
		return nil, fmt.Errorf("failed to unmarshal config: %w", err)
	}
	out := append([]string{}, c.Input...)
	// Fisher-Yates with crypto/rand.
	for i := len(out) - 1; i > 0; i-- {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(i+1)))
		if err != nil {
			return nil, err
		}
		j := int(n.Int64())
		out[i], out[j] = out[j], out[i]
	}
	if c.ResultCount != nil {
		if *c.ResultCount < 0 || *c.ResultCount > len(out) {
			return nil, fmt.Errorf("resultCount %d is more than the %d input values", *c.ResultCount, len(out))
		}
		out = out[:*c.ResultCount]
	}
	return ShuffleState{Result: out}, nil
}
