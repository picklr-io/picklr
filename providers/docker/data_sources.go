package docker

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

// ReadData reads a Docker data source: an image, network, volume or
// container that already exists, or an image in its registry.
func (p *Provider) ReadData(ctx context.Context, req *pb.ReadDataRequest) (*pb.ReadDataResponse, error) {
	var cfg struct {
		Image     string `json:"image"`
		Network   string `json:"network"`
		Volume    string `json:"volume"`
		Name      string `json:"name"`
		Container string `json:"container"`
	}
	if len(req.ConfigJson) > 0 {
		if err := json.Unmarshal(req.ConfigJson, &cfg); err != nil {
			return nil, fmt.Errorf("failed to parse config: %w", err)
		}
	}
	if err := p.ensureClient(); err != nil {
		return nil, err
	}
	var out map[string]any
	switch req.Type {
	case "docker_image_data":
		img, err := p.client.ImageInspect(ctx, cfg.Image)
		if err != nil {
			return nil, fmt.Errorf("image %s: %w", cfg.Image, err)
		}
		out = map[string]any{
			"id":           img.ID,
			"repo_tags":    stringsOrEmpty(img.RepoTags),
			"repo_digests": stringsOrEmpty(img.RepoDigests),
			"created":      img.Created,
		}
	case "docker_network_data":
		res, err := p.client.NetworkInspect(ctx, cfg.Network, client.NetworkInspectOptions{})
		if err != nil {
			return nil, fmt.Errorf("network %s: %w", cfg.Network, err)
		}
		n := res.Network
		subnets, gateways := []string{}, []string{}
		for _, c := range n.IPAM.Config {
			if c.Subnet.IsValid() {
				subnets = append(subnets, c.Subnet.String())
			}
			if c.Gateway.IsValid() {
				gateways = append(gateways, c.Gateway.String())
			}
		}
		out = map[string]any{
			"id":       n.ID,
			"driver":   n.Driver,
			"internal": n.Internal,
			"subnets":  subnets,
			"gateways": gateways,
			"labels":   labelsOrEmpty(n.Labels),
		}
	case "docker_volume_data":
		res, err := p.client.VolumeInspect(ctx, cfg.Volume, client.VolumeInspectOptions{})
		if err != nil {
			return nil, fmt.Errorf("volume %s: %w", cfg.Volume, err)
		}
		v := res.Volume
		out = map[string]any{
			"name":       v.Name,
			"driver":     v.Driver,
			"mountpoint": v.Mountpoint,
			"labels":     labelsOrEmpty(v.Labels),
		}
	case "docker_container_data":
		res, err := p.client.ContainerInspect(ctx, cfg.Container, client.ContainerInspectOptions{})
		if err != nil {
			return nil, fmt.Errorf("container %s: %w", cfg.Container, err)
		}
		out = containerData(res.Container)
	case "docker_registry_image_data":
		var err error
		if out, err = p.registryImage(ctx, cfg.Name); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("unknown data source type %s", req.Type)
	}
	data, err := json.Marshal(out)
	if err != nil {
		return nil, err
	}
	return &pb.ReadDataResponse{StateJson: data}, nil
}

func stringsOrEmpty(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func labelsOrEmpty(m map[string]string) map[string]string {
	if m == nil {
		return map[string]string{}
	}
	return m
}

// registryImage asks the image's registry (with its registryAuth
// credentials) for the manifest a tag names, without pulling it.
func (p *Provider) registryImage(ctx context.Context, name string) (map[string]any, error) {
	auth, err := p.registryAuth(name)
	if err != nil {
		return nil, fmt.Errorf("failed to encode registry credentials: %w", err)
	}
	res, err := p.client.DistributionInspect(ctx, name, client.DistributionInspectOptions{EncodedRegistryAuth: auth})
	if err != nil {
		return nil, fmt.Errorf("registry image %s: %w", name, err)
	}
	digest := res.Descriptor.Digest.String()
	platforms := []string{}
	for _, pl := range res.Platforms {
		s := pl.OS + "/" + pl.Architecture
		if pl.Variant != "" {
			s += "/" + pl.Variant
		}
		platforms = append(platforms, s)
	}
	return map[string]any{
		"digest":           digest,
		"name_with_digest": repository(name) + "@" + digest,
		"platforms":        platforms,
	}, nil
}

// repository is an image reference without its tag or digest:
// "localhost:5000/app:1" is "localhost:5000/app".
func repository(name string) string {
	if i := strings.Index(name, "@"); i >= 0 {
		name = name[:i]
	}
	if i := strings.LastIndex(name, ":"); i > strings.LastIndex(name, "/") {
		name = name[:i]
	}
	return name
}

// containerData is a docker_container_data's attributes.
func containerData(c container.InspectResponse) map[string]any {
	out := map[string]any{
		"id":              c.ID,
		"name":            strings.TrimPrefix(c.Name, "/"),
		"image_id":        c.Image,
		"image":           "",
		"running":         false,
		"status":          "",
		"labels":          map[string]string{},
		"ip_addresses":    map[string]string{},
		"published_ports": map[string]int{},
	}
	if c.Config != nil {
		out["image"] = c.Config.Image
		out["labels"] = labelsOrEmpty(c.Config.Labels)
	}
	if c.State != nil {
		out["running"] = c.State.Running
		out["status"] = string(c.State.Status)
	}
	if c.NetworkSettings != nil {
		ips := map[string]string{}
		for name, ep := range c.NetworkSettings.Networks {
			if ep != nil && ep.IPAddress.IsValid() {
				ips[name] = ep.IPAddress.String()
			}
		}
		out["ip_addresses"] = ips
		if ports := publishedPorts(c); ports != nil {
			out["published_ports"] = ports
		}
	}
	return out
}
