package provider

import (
	"context"
	"time"

	"github.com/picklr-io/picklr/internal/logging"
	"github.com/picklr-io/picklr/pkg/proto/provider"
)

// loggedProvider logs every call to a provider at debug level: the RPC,
// the resource it concerns, the action a plan chose and how long it took.
// Registry.Get hands it out, so every provider call is covered.
type loggedProvider struct {
	provider.ProviderServer
	name string
}

// logCall logs one finished provider call.
func (p loggedProvider) logCall(rpc, typ, resource string, start time.Time, err error, attrs ...any) {
	log := logging.Logger()
	args := append([]any{"provider", p.name, "rpc", rpc, "type", typ}, attrs...)
	if resource != "" {
		args = append(args, "resource", resource)
	}
	args = append(args, "duration", time.Since(start).Round(time.Millisecond))
	if err != nil {
		log.Debug("provider call failed", append(args, "error", err)...)
		return
	}
	log.Debug("provider call", args...)
}

func (p loggedProvider) Configure(ctx context.Context, req *provider.ConfigureRequest) (*provider.ConfigureResponse, error) {
	start := time.Now()
	resp, err := p.ProviderServer.Configure(ctx, req)
	p.logCall("Configure", "", "", start, err)
	return resp, err
}

func (p loggedProvider) Plan(ctx context.Context, req *provider.PlanRequest) (*provider.PlanResponse, error) {
	start := time.Now()
	resp, err := p.ProviderServer.Plan(ctx, req)
	var attrs []any
	if resp != nil {
		attrs = append(attrs, "action", resp.Action.String())
	}
	p.logCall("Plan", req.GetType(), req.GetName(), start, err, attrs...)
	return resp, err
}

func (p loggedProvider) Apply(ctx context.Context, req *provider.ApplyRequest) (*provider.ApplyResponse, error) {
	start := time.Now()
	resp, err := p.ProviderServer.Apply(ctx, req)
	p.logCall("Apply", req.GetType(), req.GetName(), start, err)
	return resp, err
}

func (p loggedProvider) Read(ctx context.Context, req *provider.ReadRequest) (*provider.ReadResponse, error) {
	start := time.Now()
	resp, err := p.ProviderServer.Read(ctx, req)
	var attrs []any
	if resp != nil {
		attrs = append(attrs, "exists", resp.GetExists())
	}
	p.logCall("Read", req.GetType(), req.GetId(), start, err, attrs...)
	return resp, err
}

func (p loggedProvider) Delete(ctx context.Context, req *provider.DeleteRequest) (*provider.DeleteResponse, error) {
	start := time.Now()
	resp, err := p.ProviderServer.Delete(ctx, req)
	p.logCall("Delete", req.GetType(), req.GetId(), start, err)
	return resp, err
}

func (p loggedProvider) ReadData(ctx context.Context, req *provider.ReadDataRequest) (*provider.ReadDataResponse, error) {
	start := time.Now()
	resp, err := p.ProviderServer.ReadData(ctx, req)
	p.logCall("ReadData", req.GetType(), "", start, err)
	return resp, err
}
