// Package random is the compiled-in random provider: values generated once,
// kept in state, and generated again only when their settings change.
package random

import (
	"context"
	"encoding/json"
	"fmt"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
	"github.com/picklr-io/picklr/providers/internal/changes"
)

// Provider implements the random provider.
type Provider struct {
	pb.UnimplementedProviderServer
}

// New returns a random provider.
func New() *Provider { return &Provider{} }

func (p *Provider) GetSchema(ctx context.Context, req *pb.GetSchemaRequest) (*pb.GetSchemaResponse, error) {
	return &pb.GetSchemaResponse{}, nil
}

func (p *Provider) Configure(ctx context.Context, req *pb.ConfigureRequest) (*pb.ConfigureResponse, error) {
	return &pb.ConfigureResponse{}, nil
}

// Plan replaces a value on any change: a new setting means a new value.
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
		return &pb.PlanResponse{Action: pb.PlanResponse_NOOP}, nil
	}
	return &pb.PlanResponse{Action: pb.PlanResponse_REPLACE, ChangedAttributes: changed, RequiresReplace: changed}, nil
}

// generators make a resource type's state from its configuration.
var generators = map[string]func([]byte) (any, error){
	"random_string":   generateString,
	"random_password": generateString,
	"random_id":       generateID,
	"random_integer":  generateInteger,
	"random_uuid":     generateUUID,
	"random_shuffle":  generateShuffle,
	"random_pet":      generatePet,
	"random_bytes":    generateBytes,
}

func (p *Provider) Apply(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	if req.DesiredConfigJson == nil {
		return &pb.ApplyResponse{}, nil
	}
	gen, ok := generators[req.Type]
	if !ok {
		return nil, fmt.Errorf("unknown resource type: %s", req.Type)
	}
	state, err := gen(req.DesiredConfigJson)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", req.Type, err)
	}
	b, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	return &pb.ApplyResponse{NewStateJson: b}, nil
}

// Delete forgets the value: nothing exists outside state.
func (p *Provider) Delete(ctx context.Context, req *pb.DeleteRequest) (*pb.DeleteResponse, error) {
	return &pb.DeleteResponse{}, nil
}

// Read reports the recorded value: it can't drift.
func (p *Provider) Read(ctx context.Context, req *pb.ReadRequest) (*pb.ReadResponse, error) {
	return &pb.ReadResponse{Exists: true, NewStateJson: req.CurrentStateJson}, nil
}
