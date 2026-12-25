package decode

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func roundTrip(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	require.NoError(t, err)
	return string(b)
}

func TestDecode(t *testing.T) {
	v, err := Decode("json", []byte(`{"version":"1.2.3","big":12345678901234567890,"items":[{"id":1}]}`))
	require.NoError(t, err)
	assert.JSONEq(t, `{"version":"1.2.3","big":12345678901234567890,"items":[{"id":1}]}`, roundTrip(t, v))
	assert.Contains(t, roundTrip(t, v), "12345678901234567890", "numbers keep their digits")

	v, err = Decode("yaml", []byte("version: 1.2.3\nitems:\n  - id: 1\n    tags: [a, b]\nnested:\n  1: one\n"))
	require.Error(t, err, "integer key")
	assert.ErrorContains(t, err, "is not a string")

	v, err = Decode("yaml", []byte("version: 1.2.3\nitems:\n  - id: 1\n    tags: [a, b]\n"))
	require.NoError(t, err)
	assert.JSONEq(t, `{"version":"1.2.3","items":[{"id":1,"tags":["a","b"]}]}`, roundTrip(t, v))

	v, err = Decode("yaml", nil)
	require.NoError(t, err)
	assert.Nil(t, v)
}

func TestDecodeErrors(t *testing.T) {
	_, err := Decode("json", []byte(`{"a":`))
	assert.ErrorContains(t, err, "decoding JSON")
	_, err = Decode("json", []byte(`{} {}`))
	assert.ErrorContains(t, err, "more than one value")
	_, err = Decode("yaml", []byte("a: 1\n---\nb: 2\n"))
	assert.ErrorContains(t, err, "more than one document")
	_, err = Decode("yaml", []byte("a: [1"))
	assert.ErrorContains(t, err, "decoding YAML")
	_, err = Decode("toml", nil)
	assert.ErrorContains(t, err, "unknown decode format")
}
