package random

import (
	"regexp"
	"sort"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var uuidV4 = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

func TestGenerateUUID(t *testing.T) {
	seen := map[string]bool{}
	for range 50 {
		v, err := generateUUID([]byte(`{}`))
		require.NoError(t, err)
		u := v.(UUIDState).Result
		assert.Regexp(t, uuidV4, u)
		assert.False(t, seen[u])
		seen[u] = true
	}
}

func TestGenerateShuffle(t *testing.T) {
	in := []string{"a", "b", "c", "d", "e", "f"}
	orders := map[string]bool{}
	for range 40 {
		v, err := generateShuffle([]byte(`{"input":["a","b","c","d","e","f"]}`))
		require.NoError(t, err)
		out := v.(ShuffleState).Result
		orders[fmtList(out)] = true
		sorted := append([]string{}, out...)
		sort.Strings(sorted)
		assert.Equal(t, in, sorted, "a permutation")
	}
	assert.Greater(t, len(orders), 1, "orders differ")

	v, err := generateShuffle([]byte(`{"input":["a","b","c"],"resultCount":2}`))
	require.NoError(t, err)
	assert.Len(t, v.(ShuffleState).Result, 2)
	_, err = generateShuffle([]byte(`{"input":["a"],"resultCount":2}`))
	assert.ErrorContains(t, err, "more than the 1 input values")
	v, err = generateShuffle([]byte(`{"input":[]}`))
	require.NoError(t, err)
	assert.Empty(t, v.(ShuffleState).Result)
}

func fmtList(s []string) string {
	out := ""
	for _, v := range s {
		out += v + ","
	}
	return out
}
