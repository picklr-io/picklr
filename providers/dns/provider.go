// Package dns is the compiled-in dns provider: data sources that look up
// DNS records while planning.
package dns

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"slices"

	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

// Provider implements the dns provider.
type Provider struct {
	pb.UnimplementedProviderServer
	resolver *net.Resolver
}

// New returns a dns provider that asks the system resolver.
func New() *Provider { return &Provider{resolver: net.DefaultResolver} }

// newResolver returns a resolver that sends every query to server
// (host:port), over UDP or, for a truncated answer, TCP.
func newResolver(server string) *net.Resolver {
	return &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, network, server)
		},
	}
}

func (p *Provider) GetSchema(ctx context.Context, req *pb.GetSchemaRequest) (*pb.GetSchemaResponse, error) {
	return &pb.GetSchemaResponse{}, nil
}

// settings are the dns provider's settings.
type settings struct {
	Server string `json:"server"`
}

// Configure sets the server to ask; without one the system resolver is
// used.
func (p *Provider) Configure(ctx context.Context, req *pb.ConfigureRequest) (*pb.ConfigureResponse, error) {
	var s settings
	if len(req.ConfigJson) > 0 {
		if err := json.Unmarshal(req.ConfigJson, &s); err != nil {
			return configError(err.Error()), nil
		}
	}
	if s.Server == "" {
		p.resolver = net.DefaultResolver
		return &pb.ConfigureResponse{}, nil
	}
	if _, _, err := net.SplitHostPort(s.Server); err != nil {
		return configError(fmt.Sprintf("server %q: %v (want host:port)", s.Server, err)), nil
	}
	p.resolver = newResolver(s.Server)
	return &pb.ConfigureResponse{}, nil
}

func configError(detail string) *pb.ConfigureResponse {
	return &pb.ConfigureResponse{Diagnostics: []*pb.Diagnostic{{
		Severity: pb.Diagnostic_ERROR,
		Summary:  "Invalid dns provider configuration",
		Detail:   detail,
	}}}
}

// lookups read each data source type, from its configuration.
var lookups = map[string]func(context.Context, *net.Resolver, []byte) (any, error){
	"dns_a_record_data":    lookupAddrs("ip4"),
	"dns_aaaa_record_data": lookupAddrs("ip6"),
}

// ReadData looks up a dns data source's records.
func (p *Provider) ReadData(ctx context.Context, req *pb.ReadDataRequest) (*pb.ReadDataResponse, error) {
	lookup, ok := lookups[req.Type]
	if !ok {
		return nil, fmt.Errorf("unknown data source type %s", req.Type)
	}
	v, err := lookup(ctx, p.resolver, req.ConfigJson)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", req.Type, err)
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return &pb.ReadDataResponse{StateJson: b}, nil
}

// HostConfig names the host to look up.
type HostConfig struct {
	Host string `json:"host"`
}

func parseHost(config []byte) (string, error) {
	var c HostConfig
	if err := json.Unmarshal(config, &c); err != nil {
		return "", fmt.Errorf("failed to parse config: %w", err)
	}
	if c.Host == "" {
		return "", fmt.Errorf("host is empty")
	}
	return c.Host, nil
}

// AddrsState records a host's addresses, sorted so repeated reads of the
// same records compare equal.
type AddrsState struct {
	Host  string   `json:"host"`
	Addrs []string `json:"addrs"`
}

func lookupAddrs(network string) func(context.Context, *net.Resolver, []byte) (any, error) {
	return func(ctx context.Context, r *net.Resolver, config []byte) (any, error) {
		host, err := parseHost(config)
		if err != nil {
			return nil, err
		}
		ips, err := r.LookupIP(ctx, network, host)
		if err != nil {
			return nil, err
		}
		addrs := make([]string, 0, len(ips))
		for _, ip := range ips {
			addrs = append(addrs, ip.String())
		}
		slices.Sort(addrs)
		return AddrsState{Host: host, Addrs: slices.Compact(addrs)}, nil
	}
}
