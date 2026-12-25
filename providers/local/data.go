package local

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"unicode/utf8"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
	"github.com/picklr-io/picklr/providers/internal/decode"
)

// ReadData reads a local_file_data source.
func (p *Provider) ReadData(ctx context.Context, req *pb.ReadDataRequest) (*pb.ReadDataResponse, error) {
	if req.Type != "local_file_data" {
		return nil, fmt.Errorf("unknown data source type %s", req.Type)
	}
	var cfg struct {
		Path   string `json:"path"`
		Decode string `json:"decode"`
	}
	if err := json.Unmarshal(req.ConfigJson, &cfg); err != nil {
		return nil, fmt.Errorf("failed to parse config: %w", err)
	}
	data, err := os.ReadFile(cfg.Path)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", cfg.Path, err)
	}
	out := map[string]any{
		"content":        "",
		"content_base64": base64.StdEncoding.EncodeToString(data),
		"sha256":         digest(data),
		"size":           len(data),
	}
	for k, v := range contentHashes(data).hashMap() {
		out[k] = v
	}
	if utf8.Valid(data) {
		out["content"] = string(data)
	}
	if cfg.Decode != "" {
		v, err := decode.Decode(cfg.Decode, data)
		if err != nil {
			return nil, fmt.Errorf("local_file_data: %s: %w", cfg.Path, err)
		}
		out["decoded"] = v
	}
	b, err := json.Marshal(out)
	if err != nil {
		return nil, err
	}
	return &pb.ReadDataResponse{StateJson: b}, nil
}
