package docker

import (
	"encoding/base64"
	"encoding/json"
	"testing"

	"github.com/moby/moby/api/types/registry"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestImageRegistry(t *testing.T) {
	cases := map[string]string{
		"alpine":                          "docker.io",
		"alpine:3.20":                     "docker.io",
		"library/alpine":                  "docker.io",
		"me/app:1":                        "docker.io",
		"docker.io/me/app":                "docker.io",
		"index.docker.io/me/app":          "docker.io",
		"ghcr.io/me/app:1":                "ghcr.io",
		"localhost/app":                   "localhost",
		"localhost:5000/app":              "localhost:5000",
		"registry.example.com:5000/a/b:c": "registry.example.com:5000",
	}
	for image, want := range cases {
		assert.Equal(t, want, imageRegistry(image), image)
	}
}

func TestRegistryAuth(t *testing.T) {
	p := New()
	p.credentials = registryCredentials(map[string]any{
		"host":                             "unix:///var/run/docker.sock",
		"registryUsername:ghcr.io":         "me",
		"registryPassword:ghcr.io":         "token",
		"registryUsername:index.docker.io": "hub",
		"registryPassword:index.docker.io": "hubpass",
	})

	auth, err := p.registryAuth("ghcr.io/me/app:1")
	require.NoError(t, err)
	data, err := base64.URLEncoding.DecodeString(auth)
	require.NoError(t, err)
	var cfg registry.AuthConfig
	require.NoError(t, json.Unmarshal(data, &cfg))
	assert.Equal(t, registry.AuthConfig{Username: "me", Password: "token", ServerAddress: "ghcr.io"}, cfg)

	auth, err = p.registryAuth("me/private")
	require.NoError(t, err)
	data, _ = base64.URLEncoding.DecodeString(auth)
	require.NoError(t, json.Unmarshal(data, &cfg))
	assert.Equal(t, "hub", cfg.Username)

	auth, err = p.registryAuth("quay.io/other/app")
	require.NoError(t, err)
	assert.Empty(t, auth, "no credentials for other registries")
}
