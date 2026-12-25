// Package time is the compiled-in time provider: timestamps recorded in
// state, timestamps that rotate on a schedule, and waits.
package time

import (
	"context"
	"encoding/json"
	"fmt"
	gotime "time"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
	"github.com/picklr-io/picklr/providers/internal/changes"
)

// Provider implements the time provider.
type Provider struct {
	pb.UnimplementedProviderServer
	// now returns the current time; tests replace it.
	now func() gotime.Time
}

// New returns a time provider.
func New() *Provider { return &Provider{now: gotime.Now} }

func (p *Provider) GetSchema(ctx context.Context, req *pb.GetSchemaRequest) (*pb.GetSchemaResponse, error) {
	return &pb.GetSchemaResponse{}, nil
}

func (p *Provider) Configure(ctx context.Context, req *pb.ConfigureRequest) (*pb.ConfigureResponse, error) {
	return &pb.ConfigureResponse{}, nil
}

// inPlace lists, by type, the attributes that change without replacing the
// resource.
var inPlace = map[string]map[string]bool{
	"time_rotating": rotationSettings,
	"time_sleep":    sleepSettings,
	"time_offset":   offsetSettings,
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
	if req.Type == "time_rotating" && p.rotationDue(req.PriorStateJson) {
		changed = append(changed, "rotation")
		return &pb.PlanResponse{Action: pb.PlanResponse_REPLACE, ChangedAttributes: changed, RequiresReplace: []string{"rotation"}}, nil
	}
	if len(changed) == 0 {
		return &pb.PlanResponse{Action: pb.PlanResponse_NOOP}, nil
	}
	if forced := changes.Outside(changed, inPlace[req.Type]); len(forced) > 0 {
		return &pb.PlanResponse{Action: pb.PlanResponse_REPLACE, ChangedAttributes: changed, RequiresReplace: forced}, nil
	}
	return &pb.PlanResponse{Action: pb.PlanResponse_UPDATE, ChangedAttributes: changed}, nil
}

func (p *Provider) Apply(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	if req.DesiredConfigJson == nil {
		if _, err := p.Delete(ctx, &pb.DeleteRequest{Type: req.Type, CurrentStateJson: req.PriorStateJson}); err != nil {
			return nil, err
		}
		return &pb.ApplyResponse{}, nil
	}
	var state any
	var err error
	switch req.Type {
	case "time_static":
		state, err = p.applyStatic(req.DesiredConfigJson)
	case "time_rotating":
		state, err = p.applyRotating(req.DesiredConfigJson, req.PriorStateJson)
	case "time_offset":
		state, err = p.applyOffset(req.DesiredConfigJson, req.PriorStateJson)
	case "time_sleep":
		state, err = p.applySleep(ctx, req.DesiredConfigJson, req.PriorStateJson)
	default:
		return nil, fmt.Errorf("unknown resource type: %s", req.Type)
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", req.Type, err)
	}
	b, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	return &pb.ApplyResponse{NewStateJson: b}, nil
}

// Delete forgets the resource (nothing exists outside state), after a
// time_sleep's destroy wait.
func (p *Provider) Delete(ctx context.Context, req *pb.DeleteRequest) (*pb.DeleteResponse, error) {
	if req.Type == "time_sleep" && len(req.CurrentStateJson) > 0 {
		if err := p.destroySleep(ctx, req.CurrentStateJson); err != nil {
			return nil, fmt.Errorf("time_sleep: %w", err)
		}
	}
	return &pb.DeleteResponse{}, nil
}

// Read reports the recorded state: it can't drift.
func (p *Provider) Read(ctx context.Context, req *pb.ReadRequest) (*pb.ReadResponse, error) {
	return &pb.ReadResponse{Exists: true, NewStateJson: req.CurrentStateJson}, nil
}
