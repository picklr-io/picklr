package provider

import (
	"context"
	"fmt"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

// picklrProvider is the compiled-in "picklr" provider. Its one data source,
// picklr_remote_state, is read by the engine (which can open state
// backends), so the provider itself only answers what any provider must.
type picklrProvider struct {
	pb.UnimplementedProviderServer
}

func (picklrProvider) GetSchema(ctx context.Context, req *pb.GetSchemaRequest) (*pb.GetSchemaResponse, error) {
	return &pb.GetSchemaResponse{}, nil
}

func (picklrProvider) Configure(ctx context.Context, req *pb.ConfigureRequest) (*pb.ConfigureResponse, error) {
	return &pb.ConfigureResponse{}, nil
}

func (picklrProvider) ReadData(ctx context.Context, req *pb.ReadDataRequest) (*pb.ReadDataResponse, error) {
	return nil, fmt.Errorf("%s is read by Picklr itself, not through the provider", req.Type)
}
