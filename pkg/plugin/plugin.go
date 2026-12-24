// Package plugin runs Picklr providers as separate programs.
//
// A provider plugin is an executable named picklr-provider-<name> that calls
// Serve with its implementation of the provider gRPC service. Picklr finds
// it when a resource names a provider that isn't compiled in (see
// Discover), starts it, and talks to it over gRPC using
// github.com/hashicorp/go-plugin.
//
//	func main() {
//		plugin.Serve(&myProvider{})
//	}
package plugin

import (
	"context"
	"io"
	"os/exec"

	goplugin "github.com/hashicorp/go-plugin"
	"google.golang.org/grpc"

	"github.com/picklr-io/picklr/pkg/proto/provider"
)

// ProtocolVersion is the plugin protocol version. It changes when the
// provider service changes incompatibly; Picklr refuses plugins built for
// another version.
const ProtocolVersion = 1

// Handshake is shared by Picklr and its plugins. The magic cookie keeps a
// plugin executable from being run by hand by mistake.
var Handshake = goplugin.HandshakeConfig{
	ProtocolVersion:  ProtocolVersion,
	MagicCookieKey:   "PICKLR_PROVIDER_PLUGIN",
	MagicCookieValue: "c8a1f2e4-9d3b-4f6a-8e21-picklr-provider",
}

// pluginName is the name the provider service is dispensed under.
const pluginName = "provider"

// Serve serves the provider to Picklr. It does not return until Picklr
// stops the plugin.
func Serve(p provider.ProviderServer) {
	goplugin.Serve(&goplugin.ServeConfig{
		HandshakeConfig: Handshake,
		Plugins:         goplugin.PluginSet{pluginName: &grpcPlugin{server: p}},
		GRPCServer:      goplugin.DefaultGRPCServer,
	})
}

// Client is a running provider plugin.
type Client struct {
	client *goplugin.Client
	// Provider calls the plugin's provider service.
	Provider provider.ProviderServer
}

// Start runs the plugin executable at path and connects to its provider
// service. Plugin and go-plugin messages are written to logOutput, when it
// isn't nil. Call Kill when done with it.
func Start(path string, logOutput io.Writer) (*Client, error) {
	stderr := &stderrTail{}
	c := goplugin.NewClient(&goplugin.ClientConfig{
		Stderr:           stderr, // the process's own stderr: panics
		SyncStderr:       stderr, // what the plugin writes to os.Stderr
		HandshakeConfig:  Handshake,
		Plugins:          goplugin.PluginSet{pluginName: &grpcPlugin{}},
		Cmd:              exec.Command(path),
		AllowedProtocols: []goplugin.Protocol{goplugin.ProtocolGRPC},
		Logger:           pluginLogger(logOutput),
		Managed:          true,
	})
	rpc, err := c.Client()
	if err != nil {
		c.Kill()
		return nil, startError(path, err, c.Exited(), stderr.Lines())
	}
	raw, err := rpc.Dispense(pluginName)
	if err != nil {
		c.Kill()
		return nil, err
	}
	return &Client{client: c, Provider: crashAware{
		inner:  raw.(provider.ProviderServer),
		client: c,
		path:   path,
		stderr: stderr,
	}}, nil
}

// Kill stops the plugin.
func (c *Client) Kill() {
	c.client.Kill()
}

// CleanupClients stops every plugin started with Start that is still
// running.
func CleanupClients() {
	goplugin.CleanupClients()
}

// grpcPlugin connects go-plugin to the provider gRPC service.
type grpcPlugin struct {
	goplugin.NetRPCUnsupportedPlugin
	server provider.ProviderServer
}

func (p *grpcPlugin) GRPCServer(_ *goplugin.GRPCBroker, s *grpc.Server) error {
	provider.RegisterProviderServer(s, p.server)
	return nil
}

func (p *grpcPlugin) GRPCClient(_ context.Context, _ *goplugin.GRPCBroker, conn *grpc.ClientConn) (any, error) {
	return clientProvider{client: provider.NewProviderClient(conn)}, nil
}

// clientProvider presents a plugin's gRPC client as a ProviderServer, the
// interface the engine calls compiled-in providers through.
type clientProvider struct {
	provider.UnimplementedProviderServer
	client provider.ProviderClient
}

func (c clientProvider) GetSchema(ctx context.Context, req *provider.GetSchemaRequest) (*provider.GetSchemaResponse, error) {
	return c.client.GetSchema(ctx, req)
}

func (c clientProvider) Configure(ctx context.Context, req *provider.ConfigureRequest) (*provider.ConfigureResponse, error) {
	return c.client.Configure(ctx, req)
}

func (c clientProvider) Plan(ctx context.Context, req *provider.PlanRequest) (*provider.PlanResponse, error) {
	return c.client.Plan(ctx, req)
}

func (c clientProvider) Apply(ctx context.Context, req *provider.ApplyRequest) (*provider.ApplyResponse, error) {
	return c.client.Apply(ctx, req)
}

func (c clientProvider) Read(ctx context.Context, req *provider.ReadRequest) (*provider.ReadResponse, error) {
	return c.client.Read(ctx, req)
}

func (c clientProvider) Delete(ctx context.Context, req *provider.DeleteRequest) (*provider.DeleteResponse, error) {
	return c.client.Delete(ctx, req)
}

func (c clientProvider) ReadData(ctx context.Context, req *provider.ReadDataRequest) (*provider.ReadDataResponse, error) {
	return c.client.ReadData(ctx, req)
}
