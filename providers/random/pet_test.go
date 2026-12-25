package random

import (
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func pet(t *testing.T, config string) string {
	t.Helper()
	v, err := generatePet([]byte(config))
	require.NoError(t, err)
	return v.(PetState).Result
}

func TestGeneratePet(t *testing.T) {
	words := strings.Split(pet(t, `{}`), "-")
	require.Len(t, words, 2)
	assert.Contains(t, petAdjectives, words[0])
	assert.Contains(t, petAnimals, words[1])

	words = strings.Split(pet(t, `{"length":4,"separator":"_","prefix":"dev"}`), "_")
	require.Len(t, words, 5)
	assert.Equal(t, "dev", words[0])
	assert.Contains(t, petAdverbs, words[1])
	assert.Contains(t, petAdjectives, words[2])
	assert.Contains(t, petAdjectives, words[3])
	assert.Contains(t, petAnimals, words[4])

	assert.Contains(t, petAnimals, pet(t, `{"length":1}`))
	assert.NotContains(t, pet(t, `{"length":3,"separator":""}`), "-")

	_, err := generatePet([]byte(`{"length":-1}`))
	assert.Error(t, err)
}

func TestPetWordLists(t *testing.T) {
	for name, list := range map[string][]string{"adverbs": petAdverbs, "adjectives": petAdjectives, "animals": petAnimals} {
		assert.Greater(t, len(list), 40, name)
		sorted := slices.Clone(list)
		slices.Sort(sorted)
		assert.Equal(t, len(sorted), len(slices.Compact(sorted)), "%s has duplicates", name)
		for _, w := range list {
			assert.Equal(t, strings.ToLower(w), w, name)
		}
	}
}
