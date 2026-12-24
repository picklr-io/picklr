package docker

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/moby/moby/client"
	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

// ReadData reads a Docker data source: an image, network or volume that
// already exists.
func (p *Provider) ReadData(ctx context.Context, req *pb.ReadDataRequest) (*pb.ReadDataResponse, error) {
	var cfg struct {
		Image   string `json:"image"`
		Network string `json:"network"`
		Volume  string `json:"volume"`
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
