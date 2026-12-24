// Command crashplugin is a provider plugin for tests whose Apply panics, so Picklr's crash report can be checked.
package main

import (
	"context"

	"github.com/picklr-io/picklr/pkg/plugin"
	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

type crashProvider struct {
	pb.UnimplementedProviderServer
}

func (crashProvider) Configure(context.Context, *pb.ConfigureRequest) (*pb.ConfigureResponse, error) {
	return &pb.ConfigureResponse{}, nil
}

func (crashProvider) Plan(context.Context, *pb.PlanRequest) (*pb.PlanResponse, error) {
	return &pb.PlanResponse{Action: pb.PlanResponse_CREATE}, nil
}

func (crashProvider) Apply(context.Context, *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	panic("crashplugin: deliberate crash")
}

func main() {
	plugin.Serve(crashProvider{})
}
