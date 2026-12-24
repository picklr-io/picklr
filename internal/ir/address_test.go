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

func TestMatchAddress(t *testing.T) {
	for _, c := range []struct {
		pattern, typ, name string
		want               bool
	}{
		{"null_resource.web", "null_resource", "web", true},
		{"null_resource.web", "null_resource", "web-2", false},
		{"null_resource", "null_resource", "web", true},
		{"null_resource.web-*", "null_resource", "web-2", true},
		{"null_resource.web-*", "null_resource", "api", false},
		{"aws:S3.Bucket", "aws:S3.Bucket", "logs", true},
		{"aws:S3.Bucket", "aws:S3.BucketPolicy", "logs", false},
		{"aws:EC2.*", "aws:EC2.Vpc", "main", true},
		{"aws:EC2.*", "aws:S3.Bucket", "main", false},
		{"*.logs", "aws:S3.Bucket", "logs", true},
		{"null_resource.web-[0-9]", "null_resource", "web-3", true},
		{"null_resource.[", "null_resource", "web", false},
	} {
		if got := MatchAddress(c.pattern, c.typ, c.name); got != c.want {
			t.Errorf("MatchAddress(%q, %q, %q) = %v, want %v", c.pattern, c.typ, c.name, got, c.want)
		}
	}
}
