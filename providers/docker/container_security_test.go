package docker

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMergeLive_Security(t *testing.T) {
	live := map[string]any{
		"capAdd":      []string{"CAP_NET_ADMIN"},
		"capDrop":     []string{"ALL"},
		"privileged":  false,
		"readOnly":    true,
		"securityOpt": []string{"no-new-privileges", "label=disable"},
	}
	in := `{"capAdd":["net_admin"],"capDrop":["ALL"],"readOnly":true,"securityOpt":["no-new-privileges"]}`
	out, err := mergeLive([]byte(in), live)
	require.NoError(t, err)
	assert.JSONEq(t, in, string(out), "case, the CAP_ prefix and extra options aren't drift")

	out, err = mergeLive([]byte(`{"capAdd":["SYS_ADMIN"],"readOnly":false}`), live)
	require.NoError(t, err)
	assert.JSONEq(t, `{"capAdd":["NET_ADMIN"],"readOnly":true}`, string(out))
}
