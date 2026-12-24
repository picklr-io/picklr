package plugin

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"

	goplugin "github.com/hashicorp/go-plugin"

	"github.com/picklr-io/picklr/pkg/proto/provider"
)

// ReattachEnv names running plugins Picklr connects to instead of starting
// them: a JSON object from provider name to Reattach, as ServeDebug prints.
const ReattachEnv = "PICKLR_REATTACH_PROVIDERS"

// Reattach says where a plugin started with ServeDebug is listening.
type Reattach struct {
	Protocol        string `json:"protocol"`
	ProtocolVersion int    `json:"protocol_version"`
	Pid             int    `json:"pid"`
	Network         string `json:"network"`
	Address         string `json:"address"`
}

// ServeDebug serves the provider without Picklr starting it, for running
// a plugin under a debugger. It prints the PICKLR_REATTACH_PROVIDERS value
// that makes Picklr use it to w, then serves until ctx is cancelled;
// Picklr leaves it running between commands. name is the provider's name.
func ServeDebug(ctx context.Context, name string, p provider.ProviderServer, w io.Writer) error {
	configs := make(chan *goplugin.ReattachConfig, 1)
	closed := make(chan struct{})
	go goplugin.Serve(&goplugin.ServeConfig{
		HandshakeConfig: Handshake,
		Plugins:         goplugin.PluginSet{pluginName: &grpcPlugin{server: p}},
		GRPCServer:      goplugin.DefaultGRPCServer,
		Test: &goplugin.ServeTestConfig{
			Context:          ctx,
			ReattachConfigCh: configs,
			CloseCh:          closed,
		},
	})

	var rc *goplugin.ReattachConfig
	select {
	case rc = <-configs:
	case <-closed:
		return fmt.Errorf("plugin server stopped before it started")
	}
	value, err := json.Marshal(map[string]Reattach{name: {
		Protocol:        string(rc.Protocol),
		ProtocolVersion: rc.ProtocolVersion,
		Pid:             rc.Pid,
		Network:         rc.Addr.Network(),
		Address:         rc.Addr.String(),
	}})
	if err != nil {
		return err
	}
	fmt.Fprintf(w, "Provider %s is running for debugging. Point Picklr at it with:\n\n", name)
	fmt.Fprintf(w, "\texport %s='%s'\n\n", ReattachEnv, value)
	fmt.Fprintln(w, "Stop it to end debugging.")
	<-closed
	return nil
}

// ReattachConfigs parses PICKLR_REATTACH_PROVIDERS; unset, it is empty.
func ReattachConfigs() (map[string]Reattach, error) {
	v := os.Getenv(ReattachEnv)
	if v == "" {
		return nil, nil
	}
	var configs map[string]Reattach
	if err := json.Unmarshal([]byte(v), &configs); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", ReattachEnv, err)
	}
	return configs, nil
}

// Attach connects to a plugin started with ServeDebug. Kill on the client
// disconnects without stopping the plugin.
func Attach(r Reattach, logOutput io.Writer) (*Client, error) {
	addr, err := resolveAddr(r.Network, r.Address)
	if err != nil {
		return nil, err
	}
	c := goplugin.NewClient(&goplugin.ClientConfig{
		HandshakeConfig:  Handshake,
		Plugins:          goplugin.PluginSet{pluginName: &grpcPlugin{}},
		AllowedProtocols: []goplugin.Protocol{goplugin.ProtocolGRPC},
		Logger:           pluginLogger(logOutput),
		Reattach: &goplugin.ReattachConfig{
			Protocol:        goplugin.Protocol(r.Protocol),
			ProtocolVersion: r.ProtocolVersion,
			Addr:            addr,
			Pid:             r.Pid,
			Test:            true,
		},
	})
	rpc, err := c.Client()
	if err != nil {
		c.Kill()
		return nil, err
	}
	raw, err := rpc.Dispense(pluginName)
	if err != nil {
		c.Kill()
		return nil, err
	}
	return &Client{client: c, Provider: raw.(provider.ProviderServer)}, nil
}

func resolveAddr(network, address string) (net.Addr, error) {
	switch network {
	case "unix":
		return net.ResolveUnixAddr(network, address)
	case "tcp":
		return net.ResolveTCPAddr(network, address)
	}
	return nil, fmt.Errorf("%s: unknown network %q", ReattachEnv, network)
}
