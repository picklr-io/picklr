package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"sync"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/picklr-io/picklr/internal/ir"
	"github.com/picklr-io/picklr/pkg/plugin"
	"github.com/picklr-io/picklr/pkg/proto/provider"
	"github.com/picklr-io/picklr/providers/archive"
	"github.com/picklr-io/picklr/providers/aws"
	"github.com/picklr-io/picklr/providers/cloudinit"
	"github.com/picklr-io/picklr/providers/dns"
	"github.com/picklr-io/picklr/providers/docker"
	"github.com/picklr-io/picklr/providers/external"
	httpprovider "github.com/picklr-io/picklr/providers/http"
	"github.com/picklr-io/picklr/providers/local"
	"github.com/picklr-io/picklr/providers/null"
	"github.com/picklr-io/picklr/providers/random"
	timeprovider "github.com/picklr-io/picklr/providers/time"
	tlsprovider "github.com/picklr-io/picklr/providers/tls"
)

// Registry manages the lifecycle of providers.
type Registry struct {
	mu        sync.RWMutex
	providers map[string]provider.ProviderServer
	// plugins and pluginPaths hold the providers started as plugins.
	plugins     map[string]*plugin.Client
	pluginPaths map[string]string
}

func NewRegistry() *Registry {
	return &Registry{
		providers:   make(map[string]provider.ProviderServer),
		plugins:     make(map[string]*plugin.Client),
		pluginPaths: make(map[string]string),
	}
}

// Builtin lists the providers compiled into Picklr, which LoadProvider can load.
func Builtin() []string {
	return []string{"archive", "aws", "cloudinit", "dns", "docker", "external", "http", "local", "null", "picklr", "random", "time", "tls"}
}

// LoadProvider initializes and registers a provider: a compiled-in one, or
// else a plugin executable named picklr-provider-<name> (see PluginDirs).
func (r *Registry) LoadProvider(name string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if _, exists := r.providers[name]; exists {
		return nil
	}

	// "aws.west" is another configuration of "aws": its own instance,
	// configured with its own settings.
	var p provider.ProviderServer
	switch ir.BaseProvider(name) {
	case "null":
		p = null.New()
	case "docker":
		p = docker.New()
	case "aws":
		p = aws.New()
	case "archive":
		p = archive.New()
	case "cloudinit":
		p = cloudinit.New()
	case "dns":
		p = dns.New()
	case "external":
		p = external.New()
	case "http":
		p = httpprovider.New()
	case "local":
		p = local.New()
	case "random":
		p = random.New()
	case "time":
		p = timeprovider.New()
	case "tls":
		p = tlsprovider.New()
	case "picklr":
		p = picklrProvider{}
	default:
		return r.loadPlugin(name)
	}

	r.providers[name] = p
	return nil
}

// Register adds a provider under name, replacing any loaded one. Tests use
// it to plug in fakes.
func (r *Registry) Register(name string, p provider.ProviderServer) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.providers[name] = p
}

// Get returns a registered provider.
func (r *Registry) Get(name string) (provider.ProviderServer, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	p, ok := r.providers[name]
	if !ok {
		return nil, fmt.Errorf("provider not loaded: %s", name)
	}
	return loggedProvider{ProviderServer: p, name: name}, nil
}

// Configure passes each loaded provider its settings (from the config's
// provider blocks or from state). Providers without settings are left alone,
// as are providers that don't implement Configure.
func (r *Registry) Configure(ctx context.Context, configs map[string]any) error {
	r.mu.RLock()
	defer r.mu.RUnlock()

	names := make([]string, 0, len(r.providers))
	for name := range r.providers {
		names = append(names, name)
	}
	sort.Strings(names)

	for _, name := range names {
		cfg, ok := configs[name]
		if !ok || cfg == nil {
			continue
		}
		data, err := json.Marshal(cfg)
		if err != nil {
			return fmt.Errorf("provider %s: invalid configuration: %w", name, err)
		}
		resp, err := r.providers[name].Configure(ctx, &provider.ConfigureRequest{ConfigJson: data})
		if err != nil {
			if status.Code(err) == codes.Unimplemented {
				continue
			}
			return fmt.Errorf("configuring provider %s: %w", name, err)
		}
		for _, d := range resp.GetDiagnostics() {
			if d.Severity == provider.Diagnostic_ERROR {
				return fmt.Errorf("configuring provider %s: %s: %s", name, d.Summary, d.Detail)
			}
		}
	}
	return nil
}
