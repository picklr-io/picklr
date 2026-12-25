package docker

import (
	"context"
	"fmt"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/client"
)

// Finder reports whether Docker resources exist, for migrate-from-compose
// --import. It talks to the daemon the environment (DOCKER_HOST and so on)
// names.
type Finder struct {
	client *client.Client
}

// NewFinder connects to the daemon from the environment.
func NewFinder() (*Finder, error) {
	cli, err := client.New(client.FromEnv)
	if err != nil {
		return nil, fmt.Errorf("failed to create Docker client: %w", err)
	}
	return &Finder{client: cli}, nil
}

// Close releases the client.
func (f *Finder) Close() error { return f.client.Close() }

// Exists reports whether a resource of the Picklr type has the name.
func (f *Finder) Exists(ctx context.Context, resourceType, name string) (bool, error) {
	var err error
	switch resourceType {
	case "docker_container":
		_, err = f.client.ContainerInspect(ctx, name, client.ContainerInspectOptions{})
	case "docker_network":
		_, err = f.client.NetworkInspect(ctx, name, client.NetworkInspectOptions{})
	case "docker_volume":
		_, err = f.client.VolumeInspect(ctx, name, client.VolumeInspectOptions{})
	case "docker_image":
		_, err = f.client.ImageInspect(ctx, name)
	default:
		return false, fmt.Errorf("unknown Docker resource type %s", resourceType)
	}
	if cerrdefs.IsNotFound(err) {
		return false, nil
	}
	return err == nil, err
}
