// Package tls is the compiled-in tls provider: private keys and
// certificates generated with Go's crypto packages and kept in state.
package tls

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
	"github.com/picklr-io/picklr/providers/internal/changes"
)

// Provider implements the tls provider.
type Provider struct {
	pb.UnimplementedProviderServer
	// now returns the current time; tests replace it.
	now func() time.Time
}

// New returns a tls provider.
func New() *Provider { return &Provider{now: time.Now} }

func (p *Provider) GetSchema(ctx context.Context, req *pb.GetSchemaRequest) (*pb.GetSchemaResponse, error) {
	return &pb.GetSchemaResponse{}, nil
}

func (p *Provider) Configure(ctx context.Context, req *pb.ConfigureRequest) (*pb.ConfigureResponse, error) {
	return &pb.ConfigureResponse{}, nil
}

// Plan replaces a resource on any change: a new setting means a new key or
// certificate.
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
	if certTypes[req.Type] && p.renewalDue(req.PriorStateJson) {
		changed = append(changed, "renewal")
		return &pb.PlanResponse{Action: pb.PlanResponse_REPLACE, ChangedAttributes: changed, RequiresReplace: changed}, nil
	}
	if len(changed) == 0 {
		return &pb.PlanResponse{Action: pb.PlanResponse_NOOP}, nil
	}
	return &pb.PlanResponse{Action: pb.PlanResponse_REPLACE, ChangedAttributes: changed, RequiresReplace: changed}, nil
}

func (p *Provider) Apply(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	if req.DesiredConfigJson == nil {
		return &pb.ApplyResponse{}, nil
	}
	var state any
	var err error
	switch req.Type {
	case "tls_private_key":
		state, err = applyPrivateKey(req.DesiredConfigJson)
	case "tls_self_signed_cert":
		state, err = p.applySelfSigned(req.DesiredConfigJson)
	case "tls_cert_request":
		state, err = applyCertRequest(req.DesiredConfigJson)
	case "tls_locally_signed_cert":
		state, err = p.applyLocallySigned(req.DesiredConfigJson)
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

// Delete forgets the resource: nothing exists outside state.
func (p *Provider) Delete(ctx context.Context, req *pb.DeleteRequest) (*pb.DeleteResponse, error) {
	return &pb.DeleteResponse{}, nil
}

// Read reports the recorded state: it can't drift.
func (p *Provider) Read(ctx context.Context, req *pb.ReadRequest) (*pb.ReadResponse, error) {
	return &pb.ReadResponse{Exists: true, NewStateJson: req.CurrentStateJson}, nil
}
