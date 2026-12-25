package random

import (
	"encoding/base64"
	"encoding/hex"
	"math/big"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateID(t *testing.T) {
	v, err := generateID([]byte(`{"byteLength":4,"prefix":"app-"}`))
	require.NoError(t, err)
	st := v.(IDState)
	require.True(t, strings.HasPrefix(st.Hex, "app-"))
	b, err := hex.DecodeString(strings.TrimPrefix(st.Hex, "app-"))
	require.NoError(t, err)
	assert.Len(t, b, 4)
	assert.Equal(t, "app-"+base64.RawURLEncoding.EncodeToString(b), st.B64URL)
	assert.Equal(t, "app-"+base64.StdEncoding.EncodeToString(b), st.B64Std)
	assert.Equal(t, "app-"+new(big.Int).SetBytes(b).String(), st.Dec)

	_, err = generateID([]byte(`{"byteLength":0}`))
	assert.Error(t, err)
}

func TestGenerateInteger(t *testing.T) {
	seen := map[int64]bool{}
	for i := 0; i < 200; i++ {
		v, err := generateInteger([]byte(`{"min":-2,"max":2}`))
		require.NoError(t, err)
		n := v.(IntegerState).Result
		assert.True(t, n >= -2 && n <= 2, n)
		seen[n] = true
	}
	assert.Len(t, seen, 5, "every value in range")

	v, err := generateInteger([]byte(`{"min":7,"max":7}`))
	require.NoError(t, err)
	assert.Equal(t, int64(7), v.(IntegerState).Result)
	_, err = generateInteger([]byte(`{"min":3,"max":1}`))
	assert.ErrorContains(t, err, "less than min")
}
