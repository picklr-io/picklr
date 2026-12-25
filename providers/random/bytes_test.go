package random

import (
	"encoding/base64"
	"encoding/hex"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateBytes(t *testing.T) {
	v, err := generateBytes([]byte(`{"length":32}`))
	require.NoError(t, err)
	st := v.(BytesState)
	raw, err := base64.StdEncoding.DecodeString(st.Base64)
	require.NoError(t, err)
	assert.Len(t, raw, 32)
	assert.Equal(t, hex.EncodeToString(raw), st.Hex)

	v2, err := generateBytes([]byte(`{"length":32}`))
	require.NoError(t, err)
	assert.NotEqual(t, st.Hex, v2.(BytesState).Hex)

	_, err = generateBytes([]byte(`{"length":0}`))
	assert.Error(t, err)
}
