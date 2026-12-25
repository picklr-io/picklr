// Package local is the compiled-in local provider: files written on, and
// commands run on, the machine Picklr runs on.
package local

import (
	"context"
	"fmt"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
	"github.com/picklr-io/picklr/providers/internal/changes"
)

// Provider implements the local provider.
type Provider struct {
	pb.UnimplementedProviderServer
}

// New returns a local provider.
func New() *Provider { return &Provider{} }

func (p *Provider) GetSchema(ctx context.Context, req *pb.GetSchemaRequest) (*pb.GetSchemaResponse, error) {
	return &pb.GetSchemaResponse{}, nil
}

func (p *Provider) Configure(ctx context.Context, req *pb.ConfigureRequest) (*pb.ConfigureResponse, error) {
	return &pb.ConfigureResponse{}, nil
}

// fileInPlace are a file's attributes that are rewritten in place.
var fileInPlace = map[string]bool{"content": true, "contentBase64": true, "source": true, "mode": true, "directoryMode": true}

// AlwaysPlan makes the engine plan files whose configuration hasn't
// changed, because a file copied from `source` changes with its source.
func (p *Provider) AlwaysPlan(resourceType string) bool {
	return resourceType == "local_file" || resourceType == "local_sensitive_file"
}

// inPlace lists, by type, the attributes that change without replacing the
// resource.
var inPlace = map[string]map[string]bool{
	"local_file":           fileInPlace,
	"local_sensitive_file": fileInPlace,
	"local_command":        {"destroyCommand": true},
}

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
	if len(changed) == 0 {
		if req.Type == "local_file" || req.Type == "local_sensitive_file" {
			edited, err := sourceChanged(req.DesiredConfigJson, req.PriorStateJson)
			if err != nil {
				return nil, err
			}
			if edited {
				return &pb.PlanResponse{Action: pb.PlanResponse_UPDATE, ChangedAttributes: []string{"source"}}, nil
			}
		}
		return &pb.PlanResponse{Action: pb.PlanResponse_NOOP}, nil
	}
	if forced := changes.Outside(changed, inPlace[req.Type]); len(forced) > 0 {
		return &pb.PlanResponse{Action: pb.PlanResponse_REPLACE, ChangedAttributes: changed, RequiresReplace: forced}, nil
	}
	return &pb.PlanResponse{Action: pb.PlanResponse_UPDATE, ChangedAttributes: changed}, nil
}

func (p *Provider) Apply(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	switch req.Type {
	case "local_file", "local_sensitive_file":
		return applyFile(req)
	case "local_command":
		return applyCommand(ctx, req)
	}
	return nil, fmt.Errorf("unknown resource type: %s", req.Type)
}

// Delete removes a resource by applying no desired configuration.
func (p *Provider) Delete(ctx context.Context, req *pb.DeleteRequest) (*pb.DeleteResponse, error) {
	if _, err := p.Apply(ctx, &pb.ApplyRequest{Type: req.Type, PriorStateJson: req.CurrentStateJson}); err != nil {
		return nil, err
	}
	return &pb.DeleteResponse{}, nil
}

func (p *Provider) Read(ctx context.Context, req *pb.ReadRequest) (*pb.ReadResponse, error) {
	switch req.Type {
	case "local_file", "local_sensitive_file":
		return readFile(req)
	}
	return &pb.ReadResponse{Exists: true, NewStateJson: req.CurrentStateJson}, nil
}
