package docker

import (
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"path/filepath"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/go-archive"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	pb "github.com/picklr-io/picklr/pkg/proto/provider"
	"github.com/picklr-io/picklr/providers/internal/changes"
)

type Provider struct {
	pb.UnimplementedProviderServer
	client *client.Client
	// credentials are the registry credentials from the provider settings,
	// by registry host.
	credentials map[string]credentials
}

func New() *Provider {
	return &Provider{}
}

func (p *Provider) ensureClient() error {
	if p.client != nil {
		return nil
	}
	cli, err := client.New(client.FromEnv)
	if err != nil {
		return err
	}
	p.client = cli
	return nil
}

// settings are the provider's settings from the configuration's docker
// block. Unset ones fall back to the DOCKER_* environment variables.
type settings struct {
	Host       string `json:"host"`
	CertPath   string `json:"certPath"`
	APIVersion string `json:"apiVersion"`
}

// clientOptions returns the Docker client options for s: the environment
// first, then whatever s sets.
func clientOptions(s settings) []client.Opt {
	opts := []client.Opt{client.FromEnv}
	if s.Host != "" {
		opts = append(opts, client.WithHost(s.Host))
	}
	if s.CertPath != "" {
		opts = append(opts, client.WithTLSClientConfig(
			filepath.Join(s.CertPath, "ca.pem"),
			filepath.Join(s.CertPath, "cert.pem"),
			filepath.Join(s.CertPath, "key.pem"),
		))
	}
	if s.APIVersion != "" {
		opts = append(opts, client.WithAPIVersion(s.APIVersion))
	}
	return opts
}

func (p *Provider) Configure(ctx context.Context, req *pb.ConfigureRequest) (*pb.ConfigureResponse, error) {
	if len(req.ConfigJson) > 0 {
		var s settings
		if err := json.Unmarshal(req.ConfigJson, &s); err != nil {
			return &pb.ConfigureResponse{Diagnostics: []*pb.Diagnostic{{
				Severity: pb.Diagnostic_ERROR,
				Summary:  "Invalid Docker provider configuration",
				Detail:   err.Error(),
			}}}, nil
		}
		cli, err := client.New(clientOptions(s)...)
		if err != nil {
			return &pb.ConfigureResponse{Diagnostics: []*pb.Diagnostic{{
				Severity: pb.Diagnostic_ERROR,
				Summary:  "Failed to create Docker client",
				Detail:   err.Error(),
			}}}, nil
		}
		var raw map[string]any
		_ = json.Unmarshal(req.ConfigJson, &raw)
		p.client = cli
		p.credentials = registryCredentials(raw)
		return &pb.ConfigureResponse{}, nil
	}
	if err := p.ensureClient(); err != nil {
		return &pb.ConfigureResponse{
			Diagnostics: []*pb.Diagnostic{
				{
					Severity: pb.Diagnostic_ERROR,
					Summary:  "Failed to create Docker client",
					Detail:   err.Error(),
				},
			},
		}, nil
	}
	return &pb.ConfigureResponse{}, nil
}

// Plan is only consulted when a resource's inputs differ from what was last
// applied (the engine short-circuits unchanged resources). Docker networks,
// volumes, images and containers can't be modified in place, so any change
// replaces the resource.
func (p *Provider) Plan(ctx context.Context, req *pb.PlanRequest) (*pb.PlanResponse, error) {
	if req.DesiredConfigJson == nil && req.PriorStateJson != nil {
		return &pb.PlanResponse{Action: pb.PlanResponse_DELETE}, nil
	}
	if req.PriorStateJson == nil {
		return &pb.PlanResponse{Action: pb.PlanResponse_CREATE}, nil
	}
	// Docker objects are immutable once created, apart from a container's
	// restart policy: every other change replaces them.
	changed, err := changes.Keys(req.PriorInputsJson, req.DesiredConfigJson)
	if err != nil || len(req.PriorInputsJson) == 0 {
		return &pb.PlanResponse{Action: pb.PlanResponse_REPLACE}, nil
	}
	if req.Type == "docker_image" {
		if rebuild, err := contextChanged(req.PriorStateJson, req.DesiredConfigJson); err != nil {
			return nil, err
		} else if rebuild && !containsString(changed, "buildContext") {
			changed = append(changed, "buildContext")
		}
		if p.tagMoved(ctx, req.PriorStateJson, req.DesiredConfigJson) && !containsString(changed, "name") {
			changed = append(changed, "name")
		}
	}
	if req.Type == "docker_tag" && p.tagSourceMoved(ctx, req.PriorStateJson, req.DesiredConfigJson) && !containsString(changed, "sourceImage") {
		changed = append(changed, "sourceImage")
	}
	if len(changed) == 0 {
		return &pb.PlanResponse{Action: pb.PlanResponse_NOOP}, nil
	}
	forced := changed
	switch req.Type {
	case "docker_container":
		forced = append(changes.Outside(changed, containerInPlace), removedLimits(req.PriorInputsJson, req.DesiredConfigJson)...)
	case "docker_image":
		forced = changes.Outside(changed, imageInPlace)
	}
	if len(forced) == 0 {
		return &pb.PlanResponse{Action: pb.PlanResponse_UPDATE, ChangedAttributes: changed}, nil
	}
	return &pb.PlanResponse{Action: pb.PlanResponse_REPLACE, ChangedAttributes: changed, RequiresReplace: forced}, nil
}

// Delete removes a resource by routing to its apply function with no desired
// configuration, which performs the deletion.
func (p *Provider) Delete(ctx context.Context, req *pb.DeleteRequest) (*pb.DeleteResponse, error) {
	prior := req.CurrentStateJson
	if len(prior) == 0 && req.Id != "" {
		prior, _ = json.Marshal(map[string]string{"id": req.Id})
	}
	if _, err := p.Apply(ctx, &pb.ApplyRequest{Type: req.Type, PriorStateJson: prior}); err != nil {
		return nil, err
	}
	return &pb.DeleteResponse{}, nil
}

// Read reports whether the resource recorded in state still exists, so
// refresh can drop deleted ones and the next apply recreates them. For
// containers, networks and volumes it also returns the recorded inputs with
// live values (new_inputs_json), so a change made outside Picklr shows as
// drift and the next plan replaces the resource.
func (p *Provider) Read(ctx context.Context, req *pb.ReadRequest) (*pb.ReadResponse, error) {
	unchanged := &pb.ReadResponse{NewStateJson: req.CurrentStateJson, Exists: true}
	var state map[string]any
	if len(req.CurrentStateJson) > 0 {
		if err := json.Unmarshal(req.CurrentStateJson, &state); err != nil {
			return nil, fmt.Errorf("failed to unmarshal state: %w", err)
		}
	}
	// An imported resource has no state yet: seed it from the ID.
	importing := len(req.CurrentStateJson) == 0 && req.Id != ""
	if importing {
		key := "id"
		if req.Type == "docker_volume" {
			key = "name"
		}
		state = map[string]any{key: req.Id}
		seeded, err := json.Marshal(state)
		if err != nil {
			return nil, err
		}
		unchanged.NewStateJson = seeded
	}
	str := func(k string) string { s, _ := state[k].(string); return s }

	// inspect looks the resource up and returns the live values of the
	// attributes drift detection compares.
	var inspect func() (map[string]any, error)
	switch req.Type {
	case "docker_container":
		if id := orString(req.Id, str("id")); id != "" {
			inspect = func() (map[string]any, error) {
				res, err := p.client.ContainerInspect(ctx, id, client.ContainerInspectOptions{})
				if err != nil {
					return nil, err
				}
				live := liveContainer(res.Container)
				if recordsPlatform(req.CurrentInputsJson) {
					p.livePlatform(ctx, live, res.Container.Image)
				}
				p.resolveContainerModes(ctx, live)
				return live, nil
			}
		}
	case "docker_network":
		if id := orString(str("id"), str("name")); id != "" {
			inspect = func() (map[string]any, error) {
				res, err := p.client.NetworkInspect(ctx, id, client.NetworkInspectOptions{})
				if err != nil {
					return nil, err
				}
				return map[string]any{
					"driver":     res.Network.Driver,
					"internal":   res.Network.Internal,
					"labels":     res.Network.Labels,
					"ipam":       liveIPAM(res.Network.IPAM.Config),
					"enableIpv6": res.Network.EnableIPv6,
					"attachable": res.Network.Attachable,
					"options":    res.Network.Options,
				}, nil
			}
		}
	case "docker_volume":
		if name := str("name"); name != "" {
			inspect = func() (map[string]any, error) {
				res, err := p.client.VolumeInspect(ctx, name, client.VolumeInspectOptions{})
				if err != nil {
					return nil, err
				}
				return map[string]any{
					"driver":     res.Volume.Driver,
					"driverOpts": res.Volume.Options,
					"labels":     res.Volume.Labels,
				}, nil
			}
		}
	case "docker_image":
		if id := orString(str("id"), str("name")); id != "" {
			inspect = func() (map[string]any, error) {
				res, err := p.client.ImageInspect(ctx, id)
				if err != nil {
					return nil, err
				}
				// The tags that still name this image: one removed or
				// moved to another image is drift, restored in place.
				return map[string]any{"tags": res.RepoTags}, nil
			}
		}
	}
	if req.Type == "docker_tag" && !importing {
		var st TagState
		if err := json.Unmarshal(req.CurrentStateJson, &st); err != nil {
			return nil, fmt.Errorf("failed to unmarshal state: %w", err)
		}
		if err := p.ensureClient(); err != nil {
			return nil, err
		}
		exists, err := p.readTag(ctx, st)
		if err != nil {
			return nil, err
		}
		if !exists {
			return &pb.ReadResponse{Exists: false}, nil
		}
		return unchanged, nil
	}
	if inspect == nil {
		if importing {
			return nil, fmt.Errorf("%s can't be imported", req.Type)
		}
		return unchanged, nil
	}
	if err := p.ensureClient(); err != nil {
		return nil, err
	}
	live, err := inspect()
	if err != nil {
		if cerrdefs.IsNotFound(err) {
			return &pb.ReadResponse{Exists: false}, nil
		}
		return nil, fmt.Errorf("failed to inspect %s: %w", req.Type, err)
	}
	inputs, err := mergeLive(req.CurrentInputsJson, live)
	if err != nil {
		return nil, err
	}
	unchanged.NewInputsJson = inputs
	return unchanged, nil
}

func orString(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func (p *Provider) Apply(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	if err := p.ensureClient(); err != nil {
		return nil, err
	}

	switch req.Type {
	case "docker_container":
		return p.applyContainer(ctx, req)
	case "docker_network":
		return p.applyNetwork(ctx, req)
	case "docker_volume":
		return p.applyVolume(ctx, req)
	case "docker_image":
		return p.applyImage(ctx, req)
	case "docker_tag":
		return p.applyTag(ctx, req)
	}

	return nil, fmt.Errorf("unknown resource type: %s", req.Type)
}

func (p *Provider) applyImage(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	// DELETE
	if req.DesiredConfigJson == nil {
		var prior ImageState
		if err := json.Unmarshal(req.PriorStateJson, &prior); err != nil {
			return nil, fmt.Errorf("failed to unmarshal prior state: %w", err)
		}
		if prior.ID != "" && !prior.KeepLocally {
			_, err := p.client.ImageRemove(ctx, prior.ID, client.ImageRemoveOptions{Force: true})
			if err != nil {
				if !cerrdefs.IsNotFound(err) {
					return nil, fmt.Errorf("failed to remove image: %w", err)
				}
			}
		}
		return &pb.ApplyResponse{}, nil
	}

	var desired ImageConfig
	if err := json.Unmarshal(req.DesiredConfigJson, &desired); err != nil {
		return nil, fmt.Errorf("failed to unmarshal desired config: %w", err)
	}

	// An update only changes keepLocally and tags (imageInPlace); every
	// other change is a replacement, which the engine applies as a create.
	if len(req.PriorStateJson) > 0 {
		var prior ImageState
		if err := json.Unmarshal(req.PriorStateJson, &prior); err != nil {
			return nil, fmt.Errorf("failed to unmarshal prior state: %w", err)
		}
		if err := p.retag(ctx, desired.Name, prior.Tags, desired.Tags); err != nil {
			return nil, err
		}
		if desired.Push {
			// Push what wasn't pushed before: everything when push was just
			// turned on, otherwise the new tags.
			refs := newTags(prior.Tags, desired.Tags)
			if prior.RepoDigest == "" {
				refs = append([]string{desired.Name}, desired.Tags...)
			}
			digest, err := p.pushImage(ctx, desired.Name, refs)
			if err != nil {
				return nil, err
			}
			if digest != "" {
				prior.RepoDigest = digest
			}
		} else if desired.BuildContext != "" {
			// A pulled image keeps the digest it was pulled at.
			prior.RepoDigest = ""
		}
		if desired.BuildContext == "" && prior.RepoDigest == "" {
			// State from before pulls recorded their digest: record it now,
			// so keepUpdated has one to compare.
			if inspect, err := p.client.ImageInspect(ctx, desired.Name); err == nil {
				prior.RepoDigest = repoDigest(inspect.RepoDigests, desired.Name)
			}
		}
		prior.KeepLocally = desired.KeepLocally
		prior.Tags = desired.Tags
		stateJSON, _ := json.Marshal(prior)
		return &pb.ApplyResponse{NewStateJson: stateJSON}, nil
	}

	var platforms []ocispec.Platform
	if desired.Platform != "" {
		platform, err := parsePlatform(desired.Platform)
		if err != nil {
			return nil, err
		}
		platforms = []ocispec.Platform{platform}
	}

	var hash string
	// BUILD
	if desired.BuildContext != "" {
		var err error
		if hash, err = contextHash(desired.BuildContext); err != nil {
			return nil, err
		}
		excludes, err := dockerignorePatterns(desired.BuildContext)
		if err != nil {
			return nil, fmt.Errorf("reading .dockerignore: %w", err)
		}
		tar, err := archive.TarWithOptions(desired.BuildContext, &archive.TarOptions{ExcludePatterns: excludes})
		if err != nil {
			return nil, fmt.Errorf("failed to create build context tar: %w", err)
		}

		opts := client.ImageBuildOptions{
			Tags:        []string{desired.Name},
			Dockerfile:  desired.Dockerfile,
			Remove:      true,
			Labels:      desired.Labels,
			Target:      desired.Target,
			Platforms:   platforms,
			NoCache:     desired.NoCache || desired.Force,
			PullParent:  desired.Pull || desired.Force,
			CacheFrom:   desired.CacheFrom,
			NetworkMode: desired.Network,
			ExtraHosts:  buildHosts(desired.ExtraHosts),
			ShmSize:     desired.ShmSize,
		}
		if len(desired.BuildArgs) > 0 {
			opts.BuildArgs = make(map[string]*string, len(desired.BuildArgs))
			for k, v := range desired.BuildArgs {
				opts.BuildArgs[k] = &v
			}
		}

		resp, err := p.client.ImageBuild(ctx, tar, opts)
		if err != nil {
			return nil, fmt.Errorf("failed to build image: %w", err)
		}
		defer resp.Body.Close()
		if err := readStream(resp.Body); err != nil {
			return nil, fmt.Errorf("failed to build image %s: %w", desired.Name, err)
		}
	} else {
		// PULL only
		auth, err := p.registryAuth(desired.Name)
		if err != nil {
			return nil, fmt.Errorf("failed to encode registry credentials: %w", err)
		}
		reader, err := p.client.ImagePull(ctx, desired.Name, client.ImagePullOptions{RegistryAuth: auth, Platforms: platforms})
		if err != nil {
			return nil, fmt.Errorf("failed to pull image: %w", err)
		}
		err = readStream(reader)
		reader.Close()
		if err != nil {
			return nil, fmt.Errorf("failed to pull image %s: %w", desired.Name, err)
		}
	}

	if err := p.retag(ctx, desired.Name, nil, desired.Tags); err != nil {
		return nil, err
	}

	// Inspect to get ID
	inspect, err := p.client.ImageInspect(ctx, desired.Name)
	if err != nil {
		return nil, fmt.Errorf("failed to inspect built image: %w", err)
	}

	newState := ImageState{
		ID:          inspect.ID,
		Name:        desired.Name,
		ContextHash: hash,
		KeepLocally: desired.KeepLocally,
		Tags:        desired.Tags,
	}
	if desired.BuildContext == "" {
		newState.RepoDigest = repoDigest(inspect.RepoDigests, desired.Name)
	}
	if desired.Push {
		digest, err := p.pushImage(ctx, desired.Name, append([]string{desired.Name}, desired.Tags...))
		if err != nil {
			return nil, err
		}
		newState.RepoDigest = digest
	}
	stateJSON, _ := json.Marshal(newState)

	return &pb.ApplyResponse{NewStateJson: stateJSON}, nil
}

func (p *Provider) applyContainer(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	if req.DesiredConfigJson == nil { // Deletion
		var prior ContainerState
		if err := json.Unmarshal(req.PriorStateJson, &prior); err != nil {
			return nil, fmt.Errorf("failed to unmarshal prior state: %w", err)
		}

		if prior.ID != "" {
			p.runPreStop(ctx, prior)
			timeout := 10 // seconds
			_, _ = p.client.ContainerStop(ctx, prior.ID, client.ContainerStopOptions{Timeout: &timeout})
			if _, err := p.client.ContainerRemove(ctx, prior.ID, client.ContainerRemoveOptions{Force: true}); err != nil {
				if !cerrdefs.IsNotFound(err) {
					return nil, fmt.Errorf("failed to remove container: %w", err)
				}
			}
		}
		return &pb.ApplyResponse{}, nil
	}

	var desired ContainerConfig
	if err := json.Unmarshal(req.DesiredConfigJson, &desired); err != nil {
		return nil, fmt.Errorf("failed to unmarshal desired config: %w", err)
	}

	// An existing container with a desired config is an in-place update,
	// which Plan allows only for the restart policy and resource limits.
	if len(req.PriorStateJson) > 0 {
		var prior ContainerState
		if err := json.Unmarshal(req.PriorStateJson, &prior); err != nil {
			return nil, fmt.Errorf("failed to unmarshal prior state: %w", err)
		}
		resources := containerResources(desired)
		if _, err := p.client.ContainerUpdate(ctx, prior.ID, client.ContainerUpdateOptions{
			RestartPolicy: &container.RestartPolicy{Name: restartMode(desired.Restart)},
			Resources:     &resources,
		}); err != nil {
			return nil, fmt.Errorf("failed to update container %s: %w", prior.Name, err)
		}
		// Hooks change in place: postStart runs only when a container
		// starts, and preStop is read from state on delete.
		prior.PreStop = desired.PreStop
		stateJSON, _ := json.Marshal(prior)
		return &pb.ApplyResponse{NewStateJson: stateJSON}, nil
	}

	var platform *ocispec.Platform
	if desired.Platform != "" {
		pl, err := parsePlatform(desired.Platform)
		if err != nil {
			return nil, err
		}
		platform = &pl
	}

	// Like `docker run`, pull the image only when it isn't present locally
	// (for the configured platform), unless pullPolicy says otherwise
	// (manage updates with a docker_image resource).
	img, err := p.client.ImageInspect(ctx, desired.Image)
	if err != nil && !cerrdefs.IsNotFound(err) {
		return nil, fmt.Errorf("failed to inspect image %s: %w", desired.Image, err)
	}
	missing := err != nil || (platform != nil && !samePlatform(*platform, img.Os, img.Architecture, img.Variant))
	if missing && desired.PullPolicy == "never" {
		return nil, fmt.Errorf("image %s isn't present and pullPolicy is \"never\"", desired.Image)
	}
	if missing || desired.PullPolicy == "always" {
		auth, err := p.registryAuth(desired.Image)
		if err != nil {
			return nil, fmt.Errorf("failed to encode registry credentials: %w", err)
		}
		var platforms []ocispec.Platform
		if platform != nil {
			platforms = []ocispec.Platform{*platform}
		}
		reader, err := p.client.ImagePull(ctx, desired.Image, client.ImagePullOptions{RegistryAuth: auth, Platforms: platforms})
		if err != nil {
			return nil, fmt.Errorf("failed to pull image %s: %w", desired.Image, err)
		}
		err = readStream(reader)
		reader.Close()
		if err != nil {
			return nil, fmt.Errorf("failed to pull image %s: %w", desired.Image, err)
		}
	}

	portBindings := network.PortMap{}
	exposed := network.PortSet{}
	for hostPort, containerPort := range desired.Ports {
		port, err := network.ParsePort(fmt.Sprintf("%d/tcp", containerPort))
		if err != nil {
			return nil, fmt.Errorf("invalid container port %d: %w", containerPort, err)
		}
		exposed[port] = struct{}{}
		portBindings[port] = append(portBindings[port], network.PortBinding{
			HostIP:   netip.IPv4Unspecified(),
			HostPort: hostPort,
		})
	}
	if err := publishPorts(desired.Publish, portBindings, exposed); err != nil {
		return nil, err
	}

	var binds []string
	for _, v := range desired.Volumes {
		binds = append(binds, containerBind(v))
	}

	hostConfig := &container.HostConfig{
		PortBindings: portBindings,
		Binds:        binds,
	}
	if len(desired.Networks) > 0 {
		hostConfig.NetworkMode = container.NetworkMode(desired.Networks[0])
	}
	if desired.NetworkMode != "" {
		hostConfig.NetworkMode = container.NetworkMode(desired.NetworkMode)
	}
	endpoint, err := firstNetwork(desired)
	if err != nil {
		return nil, err
	}

	if desired.Restart != "" {
		hostConfig.RestartPolicy = container.RestartPolicy{Name: restartMode(desired.Restart)}
	}
	hostConfig.Resources = containerResources(desired)
	// Device limits are set only on create: changing them replaces the
	// container.
	desired.blkioDevices.apply(&hostConfig.Resources)
	mounts, err := containerMounts(desired.Mounts)
	if err != nil {
		return nil, err
	}
	hostConfig.Mounts = mounts
	hostConfig.ShmSize = desired.ShmSize
	hostConfig.Sysctls = desired.Sysctls
	hostConfig.Resources.Devices = containerDevices(desired.Devices)
	hostConfig.Ulimits = containerUlimits(desired.Ulimits)
	if err := applyDNS(hostConfig, desired); err != nil {
		return nil, err
	}
	hostConfig.CapAdd = desired.CapAdd
	hostConfig.CapDrop = desired.CapDrop
	hostConfig.Privileged = desired.Privileged
	hostConfig.ReadonlyRootfs = desired.ReadOnly
	hostConfig.SecurityOpt = desired.SecurityOpt
	hostConfig.GroupAdd = desired.GroupAdd
	hostConfig.PidMode = container.PidMode(desired.PidMode)
	hostConfig.IpcMode = container.IpcMode(desired.IpcMode)
	hostConfig.UsernsMode = container.UsernsMode(desired.UsernsMode)
	hostConfig.UTSMode = container.UTSMode(desired.UTSMode)
	hostConfig.Links = containerLinks(desired.Links)
	hostConfig.CgroupnsMode = container.CgroupnsMode(desired.CgroupnsMode)
	hostConfig.DeviceCgroupRules = desired.DeviceRules
	if len(desired.Annotations) > 0 {
		hostConfig.Annotations = desired.Annotations
	}
	hostConfig.DeviceRequests = deviceRequests(desired.Gpus)
	if len(desired.Tmpfs) > 0 {
		hostConfig.Tmpfs = desired.Tmpfs
	}
	hostConfig.CgroupParent = desired.CgroupParent
	hostConfig.Runtime = desired.Runtime
	hostConfig.VolumesFrom = desired.VolumesFrom
	if desired.OomScoreAdj != nil {
		hostConfig.OomScoreAdj = *desired.OomScoreAdj
	}
	if desired.OomKillOff {
		off := true
		hostConfig.OomKillDisable = &off
	}
	hostConfig.MemorySwappiness = desired.Swappiness
	if desired.Init {
		init := true
		hostConfig.Init = &init
	}

	if desired.Logging != nil {
		hostConfig.LogConfig = container.LogConfig{
			Type:   desired.Logging.Driver,
			Config: desired.Logging.Options,
		}
	}

	// Mount secrets
	for _, secret := range desired.Secrets {
		hostConfig.Binds = append(hostConfig.Binds, secretBind(secret.File, secret.Target))
	}

	config := &container.Config{
		Image:        desired.Image,
		ExposedPorts: exposed,
		Cmd:          desired.Command,
		Env:          mapToEnvList(desired.Env),
		Labels:       desired.Labels,
		WorkingDir:   desired.WorkingDir,
		User:         desired.User,
		Entrypoint:   desired.Entrypoint,
		Hostname:     desired.Hostname,
		Domainname:   desired.Domainname,
		StopSignal:   desired.StopSignal,
		StopTimeout:  desired.StopTimeout,
		Tty:          desired.Tty,
		OpenStdin:    desired.StdinOpen,
	}

	if hc := desired.Healthcheck; hc != nil && (hc.Disable || len(hc.Test) == 0) {
		// Test NONE turns off the image's healthcheck.
		config.Healthcheck = &container.HealthConfig{Test: []string{"NONE"}}
	} else if hc != nil {
		test := hc.Test

		interval, _ := time.ParseDuration(desired.Healthcheck.Interval)
		timeout, _ := time.ParseDuration(desired.Healthcheck.Timeout)
		startPeriod, _ := time.ParseDuration(desired.Healthcheck.StartPeriod)
		startInterval, _ := time.ParseDuration(desired.Healthcheck.StartInterval)

		config.Healthcheck = &container.HealthConfig{
			Test:          test,
			Interval:      interval,
			Timeout:       timeout,
			StartPeriod:   startPeriod,
			StartInterval: startInterval,
			Retries:       desired.Healthcheck.Retries,
		}
	}

	resp, err := p.client.ContainerCreate(ctx, client.ContainerCreateOptions{
		Config:           config,
		HostConfig:       hostConfig,
		NetworkingConfig: endpoint,
		Name:             desired.Name,
		Platform:         platform,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to create container: %w", err)
	}
	if err := p.connectNetworks(ctx, resp.ID, desired.Networks, desired.Aliases); err != nil {
		p.removeFailed(resp.ID)
		return nil, fmt.Errorf("container %s: %w", desired.Name, err)
	}

	if err := p.uploadFiles(ctx, resp.ID, desired.Uploads); err != nil {
		p.removeFailed(resp.ID)
		return nil, fmt.Errorf("container %s: %w", desired.Name, err)
	}

	if _, err := p.client.ContainerStart(ctx, resp.ID, client.ContainerStartOptions{}); err != nil {
		// Like a failed check, don't leave the created container behind:
		// nothing records it, and its name would block the next apply.
		p.removeFailed(resp.ID)
		return nil, fmt.Errorf("failed to start container: %w", err)
	}
	var exitCode *int64
	var output string
	if desired.Attach {
		code, logs, err := p.runToExit(ctx, resp.ID, desired.WaitTimeout, desired.Logs)
		if err != nil {
			p.removeFailed(resp.ID)
			return nil, fmt.Errorf("container %s: %w", desired.Name, err)
		}
		exitCode, output = &code, logs
	} else if desired.Wait {
		timeout := defaultWaitTimeout
		if desired.WaitTimeout != "" {
			d, err := time.ParseDuration(desired.WaitTimeout)
			if err != nil {
				p.removeFailed(resp.ID)
				return nil, fmt.Errorf("invalid waitTimeout %q: %w", desired.WaitTimeout, err)
			}
			timeout = d
		}
		if err := p.waitHealthy(ctx, resp.ID, timeout); err != nil {
			p.removeFailed(resp.ID)
			return nil, fmt.Errorf("container %s: %w", desired.Name, err)
		}
	} else if desired.MustRun == nil || *desired.MustRun {
		if err := p.checkRunning(ctx, resp.ID); err != nil {
			p.removeFailed(resp.ID)
			return nil, fmt.Errorf("container %s: %w (set mustRun = false for a container that is meant to exit)", desired.Name, err)
		}
	}

	for i, h := range desired.PostStart {
		if err := p.runHook(ctx, resp.ID, h); err != nil {
			p.removeFailed(resp.ID)
			return nil, fmt.Errorf("container %s: postStart hook %d: %w", desired.Name, i+1, err)
		}
	}

	newState := ContainerState{
		ID:        resp.ID,
		Name:      desired.Name,
		ImageName: desired.Image,
		PreStop:   desired.PreStop,

		ExitCode:      exitCode,
		ContainerLogs: output,
	}
	if len(desired.Publish) > 0 {
		if res, err := p.client.ContainerInspect(ctx, resp.ID, client.ContainerInspectOptions{}); err == nil {
			newState.PublishedPorts = publishedPorts(res.Container)
		}
	}
	stateJSON, _ := json.Marshal(newState)

	return &pb.ApplyResponse{NewStateJson: stateJSON}, nil
}

func (p *Provider) applyNetwork(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	if req.DesiredConfigJson == nil {
		var prior NetworkState
		if err := json.Unmarshal(req.PriorStateJson, &prior); err != nil {
			return nil, fmt.Errorf("failed to unmarshal prior state: %w", err)
		}
		if prior.ID != "" {
			if _, err := p.client.NetworkRemove(ctx, prior.ID, client.NetworkRemoveOptions{}); err != nil {
				if !cerrdefs.IsNotFound(err) {
					return nil, fmt.Errorf("failed to remove network: %w", err)
				}
			}
		}
		return &pb.ApplyResponse{}, nil
	}

	var desired NetworkConfig
	if err := json.Unmarshal(req.DesiredConfigJson, &desired); err != nil {
		return nil, fmt.Errorf("failed to unmarshal desired config: %w", err)
	}

	opts := client.NetworkCreateOptions{
		Driver:     desired.Driver,
		Internal:   desired.Internal,
		Labels:     desired.Labels,
		Attachable: desired.Attachable,
		Options:    desired.Options,
	}
	if desired.EnableIPv6 {
		opts.EnableIPv6 = &desired.EnableIPv6
	}
	if len(desired.IPAM) > 0 {
		ipam, err := networkIPAM(desired.IPAM)
		if err != nil {
			return nil, err
		}
		opts.IPAM = ipam
	}
	resp, err := p.client.NetworkCreate(ctx, desired.Name, opts)
	if err != nil {
		return nil, fmt.Errorf("failed to create network: %w", err)
	}

	newState := NetworkState{
		ID:     resp.ID,
		Name:   desired.Name,
		Driver: desired.Driver,
	}
	stateJSON, _ := json.Marshal(newState)

	return &pb.ApplyResponse{NewStateJson: stateJSON}, nil
}

func (p *Provider) applyVolume(ctx context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	if req.DesiredConfigJson == nil {
		var prior VolumeState
		if err := json.Unmarshal(req.PriorStateJson, &prior); err != nil {
			return nil, fmt.Errorf("failed to unmarshal prior state: %w", err)
		}
		if prior.Name != "" {
			if _, err := p.client.VolumeRemove(ctx, prior.Name, client.VolumeRemoveOptions{Force: true}); err != nil {
				if !cerrdefs.IsNotFound(err) {
					return nil, fmt.Errorf("failed to remove volume: %w", err)
				}
			}
		}
		return &pb.ApplyResponse{}, nil
	}

	var desired VolumeConfig
	if err := json.Unmarshal(req.DesiredConfigJson, &desired); err != nil {
		return nil, fmt.Errorf("failed to unmarshal desired config: %w", err)
	}

	vol, err := p.client.VolumeCreate(ctx, client.VolumeCreateOptions{
		Name:       desired.Name,
		Driver:     desired.Driver,
		DriverOpts: desired.DriverOpts,
		Labels:     desired.Labels,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to create volume: %w", err)
	}

	newState := VolumeState{
		Name:   vol.Volume.Name,
		Driver: vol.Volume.Driver,
	}
	stateJSON, _ := json.Marshal(newState)

	return &pb.ApplyResponse{NewStateJson: stateJSON}, nil
}

func mapToEnvList(m map[string]string) []string {
	var env []string
	for k, v := range m {
		env = append(env, fmt.Sprintf("%s=%s", k, v))
	}
	return env
}

type ContainerConfig struct {
	Image        string                  `json:"image"`
	Name         string                  `json:"name"`
	Command      []string                `json:"command"`
	Ports        map[string]int          `json:"ports"`
	Publish      []PublishConfig         `json:"publish"`
	Env          scalarMap               `json:"env"`
	Networks     []string                `json:"networks"`
	Aliases      []string                `json:"networkAliases"`
	NetworkMode  string                  `json:"networkMode"`
	IPv4Address  string                  `json:"ipv4Address"`
	MacAddress   string                  `json:"macAddress"`
	Volumes      []string                `json:"volumes"`
	Labels       map[string]string       `json:"labels"`
	WorkingDir   string                  `json:"workingDir"`
	User         string                  `json:"user"`
	Restart      string                  `json:"restart"`
	Memory       *int64                  `json:"memory"`
	CPUs         *float64                `json:"cpus"`
	MemoryRes    *int64                  `json:"memoryReservation"`
	MemorySwap   *int64                  `json:"memorySwap"`
	PidsLimit    *int64                  `json:"pidsLimit"`
	CPUShares    *int64                  `json:"cpuShares"`
	CPUPeriod    *int64                  `json:"cpuPeriod"`
	CPUQuota     *int64                  `json:"cpuQuota"`
	BlkioWeight  *uint16                 `json:"blkioWeight"`
	OomScoreAdj  *int                    `json:"oomScoreAdj"`
	OomKillOff   bool                    `json:"oomKillDisable"`
	Swappiness   *int64                  `json:"memorySwappiness"`
	Platform     string                  `json:"platform"`
	PullPolicy   string                  `json:"pullPolicy"`
	Domainname   string                  `json:"domainname"`
	CpusetCpus   string                  `json:"cpusetCpus"`
	GroupAdd     []string                `json:"groupAdd"`
	PidMode      string                  `json:"pidMode"`
	IpcMode      string                  `json:"ipcMode"`
	UsernsMode   string                  `json:"usernsMode"`
	UTSMode      string                  `json:"utsMode"`
	Links        map[string]string       `json:"links"`
	CgroupnsMode string                  `json:"cgroupnsMode"`
	DeviceRules  []string                `json:"deviceCgroupRules"`
	Annotations  map[string]string       `json:"annotations"`
	Gpus         []GpuRequest            `json:"gpus"`
	PostStart    []Hook                  `json:"postStart"`
	PreStop      []Hook                  `json:"preStop"`
	Uploads      []Upload                `json:"uploads"`
	Tmpfs        map[string]string       `json:"tmpfs"`
	DNSOptions   []string                `json:"dnsOptions"`
	CgroupParent string                  `json:"cgroupParent"`
	Runtime      string                  `json:"runtime"`
	VolumesFrom  []string                `json:"volumesFrom"`
	Tty          bool                    `json:"tty"`
	StdinOpen    bool                    `json:"stdinOpen"`
	Healthcheck  *HealthcheckConfig      `json:"healthcheck"`
	Logging      *LoggingConfig          `json:"logging"`
	Secrets      []SecretConfig          `json:"secrets"`
	Wait         bool                    `json:"wait"`
	WaitTimeout  string                  `json:"waitTimeout"`
	MustRun      *bool                   `json:"mustRun"`
	Attach       bool                    `json:"attach"`
	Logs         bool                    `json:"logs"`
	Mounts       []MountConfig           `json:"mounts"`
	Ulimits      map[string]UlimitConfig `json:"ulimits"`
	Devices      []DeviceConfig          `json:"devices"`
	Sysctls      map[string]string       `json:"sysctls"`
	ShmSize      int64                   `json:"shmSize"`
	Entrypoint   []string                `json:"entrypoint"`
	Hostname     string                  `json:"hostname"`
	StopSignal   string                  `json:"stopSignal"`
	StopTimeout  *int                    `json:"stopTimeout"`
	Init         bool                    `json:"init"`
	DNS          []string                `json:"dns"`
	DNSSearch    []string                `json:"dnsSearch"`
	ExtraHosts   map[string]string       `json:"extraHosts"`
	CapAdd       []string                `json:"capAdd"`
	CapDrop      []string                `json:"capDrop"`
	Privileged   bool                    `json:"privileged"`
	ReadOnly     bool                    `json:"readOnly"`
	SecurityOpt  []string                `json:"securityOpt"`

	// Per-device block IO weights and throttles.
	blkioDevices
}

type HealthcheckConfig struct {
	Test          []string `json:"test"`
	Interval      string   `json:"interval"`
	Timeout       string   `json:"timeout"`
	StartPeriod   string   `json:"startPeriod"`
	Retries       int      `json:"retries"`
	StartInterval string   `json:"startInterval"`
	Disable       bool     `json:"disable"`
}

type LoggingConfig struct {
	Driver  string            `json:"driver"`
	Options map[string]string `json:"options"`
}

type SecretConfig struct {
	Source string `json:"source"`
	Target string `json:"target"`
	File   string `json:"file"`
}

type ContainerState struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	ImageName string `json:"image"`
	// PublishedPorts maps "<containerPort>/<protocol>" to the host port the
	// daemon bound, so a random one (publish without hostPort) can be
	// referenced as ptr://docker_container/<name>/published_ports["80/tcp"].
	PublishedPorts map[string]int `json:"published_ports,omitempty"`
	// PreStop is the configured preStop hooks, kept in state because a
	// delete has only the prior state.
	PreStop []Hook `json:"pre_stop,omitempty"`
	// ExitCode and ContainerLogs are recorded for a run-once (attach)
	// container: its exit code, and its output with logs = true.
	ExitCode      *int64 `json:"exit_code,omitempty"`
	ContainerLogs string `json:"container_logs,omitempty"`
}

type NetworkConfig struct {
	Name           string            `json:"name"`
	Driver         string            `json:"driver"`
	CheckDuplicate bool              `json:"checkDuplicate"`
	Internal       bool              `json:"internal"`
	Labels         map[string]string `json:"labels"`
	IPAM           []IPAMRange       `json:"ipam"`
	EnableIPv6     bool              `json:"enableIpv6"`
	Attachable     bool              `json:"attachable"`
	Options        map[string]string `json:"options"`
}

// IPAMRange is one address range of a network (Network.pkl Ipam).
type IPAMRange struct {
	Subnet  string `json:"subnet"`
	Gateway string `json:"gateway,omitempty"`
	IPRange string `json:"ipRange,omitempty"`
}

type NetworkState struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Driver string `json:"driver"`
}

type VolumeConfig struct {
	Name       string            `json:"name"`
	Driver     string            `json:"driver"`
	DriverOpts map[string]string `json:"driverOpts"`
	Labels     map[string]string `json:"labels"`
}

type VolumeState struct {
	Name   string `json:"name"`
	Driver string `json:"driver"`
}

type ImageConfig struct {
	Name         string            `json:"name"`
	BuildContext string            `json:"buildContext"`
	Dockerfile   string            `json:"dockerfile"`
	Force        bool              `json:"force"`
	BuildArgs    map[string]string `json:"buildArgs"`
	Labels       map[string]string `json:"labels"`
	Target       string            `json:"target"`
	Platform     string            `json:"platform"`
	KeepLocally  bool              `json:"keepLocally"`
	Tags         []string          `json:"tags"`
	Push         bool              `json:"push"`
	NoCache      bool              `json:"noCache"`
	Pull         bool              `json:"pull"`
	CacheFrom    []string          `json:"cacheFrom"`
	Network      string            `json:"network"`
	ExtraHosts   map[string]string `json:"extraHosts"`
	ShmSize      int64             `json:"shmSize"`
	KeepUpdated  bool              `json:"keepUpdated"`
}

type ImageState struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// ContextHash is contextHash of the build context the image was built
	// from; a plan rebuilds the image when the files change.
	ContextHash string `json:"context_hash,omitempty"`
	// KeepLocally leaves the image on the daemon when the resource is
	// destroyed or replaced.
	KeepLocally bool `json:"keep_locally,omitempty"`
	// Tags are the extra tags applied to the image.
	Tags []string `json:"tags,omitempty"`
	// RepoDigest is the registry digest of the pushed or pulled image
	// (name@sha256:...), when push is set.
	RepoDigest string `json:"repo_digest,omitempty"`
}

// containerInPlace lists the container attributes that change without
// recreating the container.
var containerInPlace = map[string]bool{"restart": true, "memory": true, "cpus": true, "memoryReservation": true, "memorySwap": true, "pidsLimit": true, "cpuShares": true, "cpusetCpus": true, "cpuPeriod": true, "cpuQuota": true, "blkioWeight": true, "wait": true, "waitTimeout": true, "mustRun": true, "postStart": true, "preStop": true, "pullPolicy": true}

// imageInPlace lists the image attributes that change without rebuilding or
// pulling the image: what destroy does with it, its tags and pushes, and
// how the next build runs.
var imageInPlace = map[string]bool{"keepLocally": true, "tags": true, "push": true, "noCache": true, "pull": true, "cacheFrom": true, "network": true, "extraHosts": true, "shmSize": true, "keepUpdated": true}

// containerResources is the memory and CPU limits for a container. Swap is
// twice the memory, as with docker run --memory, and is set on every update so
// a later update can raise the memory past the swap set before.
func containerResources(c ContainerConfig) container.Resources {
	var r container.Resources
	if c.Memory != nil {
		r.Memory = *c.Memory
		r.MemorySwap = 2 * *c.Memory
	}
	if c.CPUs != nil {
		r.NanoCPUs = int64(*c.CPUs * 1e9)
	}
	if c.MemorySwap != nil {
		r.MemorySwap = *c.MemorySwap
	}
	if c.MemoryRes != nil {
		r.MemoryReservation = *c.MemoryRes
	}
	r.PidsLimit = c.PidsLimit
	if c.CPUShares != nil {
		r.CPUShares = *c.CPUShares
	}
	r.CpusetCpus = c.CpusetCpus
	if c.CPUPeriod != nil {
		r.CPUPeriod = *c.CPUPeriod
	}
	if c.CPUQuota != nil {
		r.CPUQuota = *c.CPUQuota
	}
	if c.BlkioWeight != nil {
		r.BlkioWeight = *c.BlkioWeight
	}
	return r
}

// removedLimits lists the resource limits set before and unset now: Docker
// can't lift a limit on a running container, so removing one replaces it.
func removedLimits(priorJSON, desiredJSON []byte) []string {
	var prior, desired ContainerConfig
	if json.Unmarshal(priorJSON, &prior) != nil || json.Unmarshal(desiredJSON, &desired) != nil {
		return nil
	}
	var out []string
	if prior.Memory != nil && desired.Memory == nil {
		out = append(out, "memory")
	}
	if prior.CPUs != nil && desired.CPUs == nil {
		out = append(out, "cpus")
	}
	if prior.MemoryRes != nil && desired.MemoryRes == nil {
		out = append(out, "memoryReservation")
	}
	if prior.MemorySwap != nil && desired.MemorySwap == nil {
		out = append(out, "memorySwap")
	}
	if prior.PidsLimit != nil && desired.PidsLimit == nil {
		out = append(out, "pidsLimit")
	}
	if prior.CPUShares != nil && desired.CPUShares == nil {
		out = append(out, "cpuShares")
	}
	if prior.CpusetCpus != "" && desired.CpusetCpus == "" {
		out = append(out, "cpusetCpus")
	}
	if prior.CPUPeriod != nil && desired.CPUPeriod == nil {
		out = append(out, "cpuPeriod")
	}
	if prior.CPUQuota != nil && desired.CPUQuota == nil {
		out = append(out, "cpuQuota")
	}
	if prior.BlkioWeight != nil && desired.BlkioWeight == nil {
		out = append(out, "blkioWeight")
	}
	return out
}

// restartMode is the Docker restart policy for the configured one; an unset
// policy is "no", Docker's default.
func restartMode(restart string) container.RestartPolicyMode {
	if restart == "" {
		return container.RestartPolicyDisabled
	}
	return container.RestartPolicyMode(restart)
}
