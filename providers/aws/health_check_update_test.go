package aws

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestHealthCheckRemovals(t *testing.T) {
	prior := []byte(`{"type":"HTTP","ip_address":"192.0.2.1","port":80,"resource_path":"/"}`)
	assert.Empty(t, healthCheckRemovals(prior, []byte(`{"type":"HTTP","ip_address":"192.0.2.2","port":8080}`)))
	assert.Equal(t, []string{"ip_address", "port"}, healthCheckRemovals(prior, []byte(`{"type":"HTTP","resource_path":"/"}`)))
}
