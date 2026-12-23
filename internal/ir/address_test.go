package ir

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseAddress(t *testing.T) {
	for addr, want := range map[string][2]string{
		"aws:S3.Bucket.logs":       {"aws:S3.Bucket", "logs"},
		"aws:EC2.Vpc.main.v2":      {"aws:EC2.Vpc", "main.v2"},
		"null_resource.db":         {"null_resource", "db"},
		"docker_container.web.app": {"docker_container", "web.app"},
	} {
		typ, name, err := ParseAddress(addr)
		require.NoError(t, err, addr)
		assert.Equal(t, want, [2]string{typ, name}, addr)
	}
	for _, bad := range []string{"aws:S3.Bucket", "aws:S3", "null_resource", ".x", "aws:S3.Bucket."} {
		_, _, err := ParseAddress(bad)
		assert.Error(t, err, bad)
	}
}
