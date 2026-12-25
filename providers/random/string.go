package random

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"math/big"
)

const (
	lowerChars   = "abcdefghijklmnopqrstuvwxyz"
	upperChars   = "ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	numericChars = "0123456789"
	// defaultSpecial is the special characters used unless overrideSpecial
	// says otherwise.
	defaultSpecial = "!@#$%&*()-_=+[]{}<>:?"
)

// CharsConfig is a random_string's (or random_password's) configuration.
type CharsConfig struct {
	Length          int               `json:"length"`
	Lower           bool              `json:"lower"`
	Upper           bool              `json:"upper"`
	Numeric         bool              `json:"numeric"`
	Special         bool              `json:"special"`
	OverrideSpecial string            `json:"overrideSpecial"`
	MinLower        int               `json:"minLower"`
	MinUpper        int               `json:"minUpper"`
	MinNumeric      int               `json:"minNumeric"`
	MinSpecial      int               `json:"minSpecial"`
	Triggers        map[string]string `json:"triggers"`
}

// StringState records the generated string.
type StringState struct {
	Result string `json:"result"`
}

func generateString(config []byte) (any, error) {
	var c CharsConfig
	if err := json.Unmarshal(config, &c); err != nil {
		return nil, fmt.Errorf("failed to unmarshal config: %w", err)
	}
	s, err := randomChars(c)
	if err != nil {
		return nil, err
	}
	return StringState{Result: s}, nil
}

// randomChars generates c.Length characters from the enabled classes, with
// at least each class's minimum, in random order.
func randomChars(c CharsConfig) (string, error) {
	special := defaultSpecial
	if c.OverrideSpecial != "" {
		special = c.OverrideSpecial
	}
	classes := []struct {
		on    bool
		chars string
		min   int
		name  string
	}{
		{c.Lower, lowerChars, c.MinLower, "lower"},
		{c.Upper, upperChars, c.MinUpper, "upper"},
		{c.Numeric, numericChars, c.MinNumeric, "numeric"},
		{c.Special, special, c.MinSpecial, "special"},
	}
	var all string
	var out []rune
	for _, cl := range classes {
		if !cl.on {
			if cl.min > 0 {
				return "", fmt.Errorf("min%s needs %s characters enabled", title(cl.name), cl.name)
			}
			continue
		}
		all += cl.chars
		for i := 0; i < cl.min; i++ {
			r, err := pick(cl.chars)
			if err != nil {
				return "", err
			}
			out = append(out, r)
		}
	}
	if all == "" {
		return "", fmt.Errorf("no character classes enabled")
	}
	if len(out) > c.Length {
		return "", fmt.Errorf("the minimum counts add up to %d, more than length %d", len(out), c.Length)
	}
	for len(out) < c.Length {
		r, err := pick(all)
		if err != nil {
			return "", err
		}
		out = append(out, r)
	}
	// Shuffle so the required characters aren't always first.
	for i := len(out) - 1; i > 0; i-- {
		j, err := randInt(i + 1)
		if err != nil {
			return "", err
		}
		out[i], out[j] = out[j], out[i]
	}
	return string(out), nil
}

func pick(chars string) (rune, error) {
	runes := []rune(chars)
	i, err := randInt(len(runes))
	if err != nil {
		return 0, err
	}
	return runes[i], nil
}

// randInt returns a uniform random integer in [0, n).
func randInt(n int) (int, error) {
	v, err := rand.Int(rand.Reader, big.NewInt(int64(n)))
	if err != nil {
		return 0, err
	}
	return int(v.Int64()), nil
}

func title(s string) string { return string(s[0]-'a'+'A') + s[1:] }
