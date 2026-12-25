// Package archive is the compiled-in archive provider: zip files built on
// the machine Picklr runs on, e.g. a Lambda function's code.
package archive

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
	"github.com/picklr-io/picklr/providers/internal/changes"
)

// Provider implements the archive provider.
type Provider struct {
	pb.UnimplementedProviderServer
}

// New returns an archive provider.
func New() *Provider { return &Provider{} }

func (p *Provider) GetSchema(ctx context.Context, req *pb.GetSchemaRequest) (*pb.GetSchemaResponse, error) {
	return &pb.GetSchemaResponse{}, nil
}

func (p *Provider) Configure(ctx context.Context, req *pb.ConfigureRequest) (*pb.ConfigureResponse, error) {
	return &pb.ConfigureResponse{}, nil
}

// AlwaysPlan makes the engine plan archives whose configuration hasn't
// changed, because the files they're built from may have.
func (p *Provider) AlwaysPlan(resourceType string) bool { return resourceType == "archive_file" }

func (p *Provider) Plan(ctx context.Context, req *pb.PlanRequest) (*pb.PlanResponse, error) {
	if req.DesiredConfigJson == nil && req.PriorStateJson != nil {
		return &pb.PlanResponse{Action: pb.PlanResponse_DELETE}, nil
	}
	if req.PriorStateJson == nil {
		return &pb.PlanResponse{Action: pb.PlanResponse_CREATE}, nil
	}
	changed, err := changes.Keys(req.PriorInputsJson, req.DesiredConfigJson)
	if err != nil || len(req.PriorInputsJson) == 0 {
		return &pb.PlanResponse{Action: pb.PlanResponse_REPLACE}, nil
	}
	if len(changed) > 0 {
		return &pb.PlanResponse{Action: pb.PlanResponse_REPLACE, ChangedAttributes: changed, RequiresReplace: changed}, nil
	}
	var cfg FileConfig
	if err := json.Unmarshal(req.DesiredConfigJson, &cfg); err != nil {
		return nil, fmt.Errorf("failed to parse config: %w", err)
	}
	var prior FileState
	if err := json.Unmarshal(req.PriorStateJson, &prior); err != nil {
		return nil, fmt.Errorf("failed to parse state: %w", err)
	}
	entries, err := cfg.entries()
	if err != nil {
		return nil, fmt.Errorf("archive_file: %w", err)
	}
	if sourcesHash(entries) != prior.SourcesHash {
		// Name the configured sources, so the plan shows what forced it.
		forced := cfg.sourceAttributes()
		return &pb.PlanResponse{Action: pb.PlanResponse_REPLACE, ChangedAttributes: forced, RequiresReplace: forced}, nil
	}
	return &pb.PlanResponse{Action: pb.PlanResponse_NOOP}, nil
}

func (p *Provider) Apply(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	if req.Type != "archive_file" {
		return nil, fmt.Errorf("unknown resource type: %s", req.Type)
	}
	if req.DesiredConfigJson == nil {
		if _, err := p.Delete(ctx, &pb.DeleteRequest{Type: req.Type, CurrentStateJson: req.PriorStateJson}); err != nil {
			return nil, err
		}
		return &pb.ApplyResponse{}, nil
	}
	var cfg FileConfig
	if err := json.Unmarshal(req.DesiredConfigJson, &cfg); err != nil {
		return nil, fmt.Errorf("failed to parse config: %w", err)
	}
	entries, err := cfg.entries()
	if err != nil {
		return nil, fmt.Errorf("archive_file: %w", err)
	}
	data, err := build(cfg.Type, entries)
	if err != nil {
		return nil, fmt.Errorf("archive_file: building the archive: %w", err)
	}
	if err := writeAtomic(cfg.OutputPath, data); err != nil {
		return nil, fmt.Errorf("archive_file: writing %s: %w", cfg.OutputPath, err)
	}
	b, err := json.Marshal(describe(cfg.OutputPath, sourcesHash(entries), len(entries), data))
	if err != nil {
		return nil, err
	}
	return &pb.ApplyResponse{NewStateJson: b}, nil
}

// Delete removes the archive; one already gone is fine.
func (p *Provider) Delete(ctx context.Context, req *pb.DeleteRequest) (*pb.DeleteResponse, error) {
	var prior FileState
	if err := json.Unmarshal(req.CurrentStateJson, &prior); err != nil {
		return nil, fmt.Errorf("failed to parse state: %w", err)
	}
	if prior.OutputPath != "" {
		if err := os.Remove(prior.OutputPath); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("archive_file: removing %s: %w", prior.OutputPath, err)
		}
	}
	return &pb.DeleteResponse{}, nil
}

// Read reports an archive that was deleted or changed outside Picklr as
// missing, so the next apply writes it again.
func (p *Provider) Read(ctx context.Context, req *pb.ReadRequest) (*pb.ReadResponse, error) {
	var prior FileState
	if err := json.Unmarshal(req.CurrentStateJson, &prior); err != nil {
		return nil, fmt.Errorf("failed to parse state: %w", err)
	}
	data, err := os.ReadFile(prior.OutputPath)
	if errors.Is(err, fs.ErrNotExist) {
		return &pb.ReadResponse{Exists: false}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("archive_file: reading %s: %w", prior.OutputPath, err)
	}
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != prior.OutputSHA256 {
		return &pb.ReadResponse{Exists: false}, nil
	}
	return &pb.ReadResponse{Exists: true, NewStateJson: req.CurrentStateJson}, nil
}
