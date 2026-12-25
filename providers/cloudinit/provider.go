// Package cloudinit is the compiled-in cloudinit provider: the
// cloudinit_config_data data source, which renders cloud-init user data.
package cloudinit

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/textproto"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

// boundary separates the parts. It is fixed so the same parts render the
// same text.
const boundary = "MIMEBOUNDARY"

// contentTypes are the part types cloud-init understands.
var contentTypes = map[string]bool{
	"text/cloud-config":   true,
	"text/x-shellscript":  true,
	"text/cloud-boothook": true,
	"text/part-handler":   true,
	"text/upstart-job":    true,
	"text/x-include-url":  true,
	"text/jinja2":         true,
}

// Provider implements the cloudinit provider.
type Provider struct {
	pb.UnimplementedProviderServer
}

// New returns a cloudinit provider.
func New() *Provider { return &Provider{} }

func (p *Provider) GetSchema(ctx context.Context, req *pb.GetSchemaRequest) (*pb.GetSchemaResponse, error) {
	return &pb.GetSchemaResponse{}, nil
}

func (p *Provider) Configure(ctx context.Context, req *pb.ConfigureRequest) (*pb.ConfigureResponse, error) {
	return &pb.ConfigureResponse{}, nil
}

// Part is one part of the configuration.
type Part struct {
	Content     string `json:"content"`
	ContentType string `json:"contentType"`
	Filename    string `json:"filename"`
	MergeType   string `json:"mergeType"`
}

// Config is a cloudinit_config_data source's configuration.
type Config struct {
	Parts        []Part `json:"parts"`
	Gzip         bool   `json:"gzip"`
	Base64Encode bool   `json:"base64Encode"`
	Raw          bool   `json:"raw"`
}

// ReadData renders a cloudinit_config_data source.
func (p *Provider) ReadData(ctx context.Context, req *pb.ReadDataRequest) (*pb.ReadDataResponse, error) {
	if req.Type != "cloudinit_config_data" {
		return nil, fmt.Errorf("unknown data source type %s", req.Type)
	}
	var cfg Config
	if err := json.Unmarshal(req.ConfigJson, &cfg); err != nil {
		return nil, fmt.Errorf("failed to parse config: %w", err)
	}
	rendered, err := cfg.render()
	if err != nil {
		return nil, fmt.Errorf("cloudinit_config_data: %w", err)
	}
	b, err := json.Marshal(map[string]string{"rendered": rendered})
	if err != nil {
		return nil, err
	}
	return &pb.ReadDataResponse{StateJson: b}, nil
}

func (cfg Config) render() (string, error) {
	if len(cfg.Parts) == 0 {
		return "", fmt.Errorf("at least one part is needed")
	}
	if cfg.Gzip && !cfg.Base64Encode {
		return "", fmt.Errorf("gzip needs base64Encode: the gzipped bytes aren't text")
	}
	if cfg.Raw && len(cfg.Parts) != 1 {
		return "", fmt.Errorf("raw renders a single part, not %d", len(cfg.Parts))
	}
	var body []byte
	if cfg.Raw {
		body = []byte(cfg.Parts[0].Content)
	} else {
		var err error
		if body, err = multipartArchive(cfg.Parts); err != nil {
			return "", err
		}
	}
	if cfg.Gzip {
		var buf bytes.Buffer
		zw, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
		if err != nil {
			return "", err
		}
		if _, err := zw.Write(body); err != nil {
			return "", err
		}
		if err := zw.Close(); err != nil {
			return "", err
		}
		body = buf.Bytes()
	}
	if cfg.Base64Encode {
		return base64.StdEncoding.EncodeToString(body), nil
	}
	return string(body), nil
}

// multipartArchive writes the parts as a MIME multipart/mixed document.
func multipartArchive(parts []Part) ([]byte, error) {
	var buf bytes.Buffer
	fmt.Fprintf(&buf, "Content-Type: multipart/mixed; boundary=%q\r\nMIME-Version: 1.0\r\n\r\n", boundary)
	w := multipart.NewWriter(&buf)
	if err := w.SetBoundary(boundary); err != nil {
		return nil, err
	}
	for i, part := range parts {
		ct := part.ContentType
		if ct == "" {
			ct = "text/x-shellscript"
		}
		if !contentTypes[ct] {
			return nil, fmt.Errorf("part %d: cloud-init doesn't understand content type %q", i+1, ct)
		}
		h := textproto.MIMEHeader{}
		h.Set("Content-Type", ct)
		h.Set("Content-Transfer-Encoding", "7bit")
		h.Set("Mime-Version", "1.0")
		if part.Filename != "" {
			h.Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", part.Filename))
		}
		if part.MergeType != "" {
			h.Set("X-Merge-Type", part.MergeType)
		}
		pw, err := w.CreatePart(h)
		if err != nil {
			return nil, err
		}
		if _, err := pw.Write([]byte(part.Content)); err != nil {
			return nil, err
		}
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Plan and Apply are never called: the provider has no resources.
func (p *Provider) Plan(ctx context.Context, req *pb.PlanRequest) (*pb.PlanResponse, error) {
	return nil, fmt.Errorf("the cloudinit provider has no resource type %s", req.Type)
}

func (p *Provider) Apply(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	return nil, fmt.Errorf("the cloudinit provider has no resource type %s", req.Type)
}
