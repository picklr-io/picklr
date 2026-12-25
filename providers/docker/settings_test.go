package docker

import (
	"context"
	"testing"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConfigure_Host(t *testing.T) {
	t.Setenv("DOCKER_HOST", "tcp://127.0.0.1:1")
	p := New()
	resp, err := p.Configure(context.Background(), &pb.ConfigureRequest{ConfigJson: []byte(`{"host":"tcp://docker.example:2375","apiVersion":"1.45"}`)})
	require.NoError(t, err)
	assert.Empty(t, resp.Diagnostics)
	assert.Equal(t, "tcp://docker.example:2375", p.client.DaemonHost())
	assert.Equal(t, "1.45", p.client.ClientVersion())

	// Without settings the environment applies.
	p = New()
	_, err = p.Configure(context.Background(), &pb.ConfigureRequest{})
	require.NoError(t, err)
	assert.Equal(t, "tcp://127.0.0.1:1", p.client.DaemonHost())

	resp, err = p.Configure(context.Background(), &pb.ConfigureRequest{ConfigJson: []byte(`{"host":"not a url"}`)})
	require.NoError(t, err)
	assert.NotEmpty(t, resp.Diagnostics)
}
