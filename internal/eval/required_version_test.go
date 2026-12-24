package eval

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestCheckRequiredVersion(t *testing.T) {
	for _, c := range []struct {
		constraint, version string
		ok                  bool
	}{
		{"", "0.39.0", true},
		{">= 0.39.0", "0.39.0", true},
		{">= 0.39.0", "v0.40.1", true},
		{">= 0.39.0", "0.38.9", false},
		{">= 0.30, < 1.0", "0.39.0", true},
		{">= 0.30, < 1.0", "1.0.0", false},
		{"~> 0.39.0", "0.39.7", true},
		{"~> 0.39.0", "0.40.0", false},
		{"~> 0.39", "0.45.0", true},
		{"~> 0.39", "1.0.0", false},
		{"0.39.0", "0.39.0", true},
		{"!= 0.39.0", "0.39.0", false},
		{"> 0.39.0", "0.39.1-rc1", true},
		{">= 9.0.0", "dev", true},     // development builds skip the check
		{">= 9.0.0", "(devel)", true}, // so do untagged module builds
		{">= 9.0.0", "v0.17.1-0.20261224091603-ae040b09f8cc+dirty", true},
		{">= 9.0.0", "v0.0.0-20261224091603-ae040b09f8cc", true},
	} {
		err := CheckRequiredVersion(c.constraint, c.version)
		assert.Equal(t, c.ok, err == nil, "%q with %s: %v", c.constraint, c.version, err)
	}
	err := CheckRequiredVersion(">= 0.40.0", "v0.39.0")
	assert.ErrorIs(t, err, ErrUnsupportedVersion)
	assert.EqualError(t, err, "unsupported Picklr version: this configuration requires Picklr >= 0.40.0, but this is Picklr 0.39.0")
	assert.Error(t, CheckRequiredVersion(">= banana", "0.39.0"))
}
