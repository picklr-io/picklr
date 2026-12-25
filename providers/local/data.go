package local

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"unicode/utf8"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

// ReadData reads a local_file_data source.
func (p *Provider) ReadData(ctx context.Context, req *pb.ReadDataRequest) (*pb.ReadDataResponse, error) {
	if req.Type != "local_file_data" {
		return nil, fmt.Errorf("unknown data source type %s", req.Type)
	}
	var cfg struct {
		Path string `json:"path"`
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
	if utf8.Valid(data) {
		out["content"] = string(data)
	}
	b, err := json.Marshal(out)
	if err != nil {
		return nil, err
	}
	return &pb.ReadDataResponse{StateJson: b}, nil
}
