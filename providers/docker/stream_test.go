package docker

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReadStream(t *testing.T) {
	ok := `{"stream":"Step 1/2 : FROM alpine\n"}
{"stream":" ---> abc\n"}
{"aux":{"ID":"sha256:abc"}}
`
	require.NoError(t, readStream(strings.NewReader(ok)))

	failed := `{"stream":"Step 2/2 : RUN exit 3\n"}
{"stream":" ---> Running in 123\n"}
{"errorDetail":{"code":3,"message":"The command '/bin/sh -c exit 3' returned a non-zero code: 3"},"error":"The command '/bin/sh -c exit 3' returned a non-zero code: 3"}
`
	err := readStream(strings.NewReader(failed))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "returned a non-zero code: 3")
	assert.Contains(t, err.Error(), "RUN exit 3", "output before the failure")

	pull := `{"status":"Pulling from library/x"}
{"error":"manifest unknown"}
`
	err = readStream(strings.NewReader(pull))
	require.EqualError(t, err, "manifest unknown")

	require.Error(t, readStream(strings.NewReader(`{"stream":`)), "truncated output")
}
