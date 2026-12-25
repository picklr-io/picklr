package docker

import (
	"encoding/base64"
	"encoding/json"
	"strings"

	"github.com/moby/moby/api/types/registry"
)

// Provider settings for registry credentials are flat strings keyed by
// registry, e.g. "registryUsername:ghcr.io", so they marshal like any other
// setting.
const (
	registryUsernamePrefix = "registryUsername:"
	registryPasswordPrefix = "registryPassword:"
)

// dockerHub is the registry of image names without a registry host.
const dockerHub = "docker.io"

// credentials holds a registry's username and password.
type credentials struct {
	Username string
	Password string
}

// registryCredentials collects the registry credentials in raw provider
// settings, by registry host.
func registryCredentials(raw map[string]any) map[string]credentials {
	creds := map[string]credentials{}
	for key, value := range raw {
		s, _ := value.(string)
		switch {
		case strings.HasPrefix(key, registryUsernamePrefix):
			host := normalizeRegistry(strings.TrimPrefix(key, registryUsernamePrefix))
			c := creds[host]
			c.Username = s
			creds[host] = c
		case strings.HasPrefix(key, registryPasswordPrefix):
			host := normalizeRegistry(strings.TrimPrefix(key, registryPasswordPrefix))
			c := creds[host]
			c.Password = s
			creds[host] = c
		}
	}
	return creds
}

// normalizeRegistry maps Docker Hub's other host names to docker.io.
func normalizeRegistry(host string) string {
	host = strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(host, "https://"), "http://"), "/")
	switch host {
	case "index.docker.io", "registry-1.docker.io", "registry.hub.docker.com":
		return dockerHub
	}
	return host
}

// imageRegistry returns the registry host of an image reference: its first
// path component when that looks like a host (has a dot or a port, or is
// localhost), else Docker Hub.
func imageRegistry(image string) string {
	first, _, found := strings.Cut(image, "/")
	if !found {
		return dockerHub
	}
	if strings.ContainsAny(first, ".:") || first == "localhost" {
		return normalizeRegistry(first)
	}
	return dockerHub
}

// registryAuth returns the encoded X-Registry-Auth value for pulling image,
// or "" when no credentials are configured for its registry.
func (p *Provider) registryAuth(image string) (string, error) {
	host := imageRegistry(image)
	c, ok := p.credentials[host]
	if !ok {
		return "", nil
	}
	data, err := json.Marshal(registry.AuthConfig{
		Username:      c.Username,
		Password:      c.Password,
		ServerAddress: host,
	})
	if err != nil {
		return "", err
	}
	return base64.URLEncoding.EncodeToString(data), nil
}
