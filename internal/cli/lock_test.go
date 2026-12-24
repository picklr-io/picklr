package cli

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResolveLockTimeout(t *testing.T) {
	env := func(v string) func(string) string {
		return func(k string) string {
			if k == "PICKLR_LOCK_TIMEOUT" {
				return v
			}
			return ""
		}
	}
	d, err := resolveLockTimeout(false, 0, env(""))
	require.NoError(t, err)
	assert.Zero(t, d)

	d, err = resolveLockTimeout(false, 0, env("2m"))
	require.NoError(t, err)
	assert.Equal(t, 2*time.Minute, d)

	d, err = resolveLockTimeout(true, 5*time.Second, env("2m"))
	require.NoError(t, err)
	assert.Equal(t, 5*time.Second, d, "the flag wins")

	_, err = resolveLockTimeout(false, 0, env("soon"))
	assert.ErrorContains(t, err, "PICKLR_LOCK_TIMEOUT")
	_, err = resolveLockTimeout(false, 0, env("-1s"))
	assert.Error(t, err)
}
