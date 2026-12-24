// Command picklr-provider-file is an example Picklr provider plugin. It
// manages local files: a `file` resource writes content to a path, and a
// `file_data` data source reads one. Build it onto PATH, into the
// project's .picklr/plugins, or into a PICKLR_PLUGIN_PATH directory:
//
//	go build -o .picklr/plugins/picklr-provider-file ./examples/plugin-file
//
// Configurations can import its schema from the plugin itself:
//
//	import "picklr:/plugins/file.pkl" as File
package main

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"

	"github.com/picklr-io/picklr/pkg/plugin"
	pb "github.com/picklr-io/picklr/pkg/proto/provider"
)

func main() {
	// -debug runs the plugin standalone, for a debugger: it prints the
	// PICKLR_REATTACH_PROVIDERS value that points Picklr at it.
	if len(os.Args) > 1 && os.Args[1] == "-debug" {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		if err := plugin.ServeDebug(ctx, "file", &fileProvider{}, os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	plugin.Serve(&fileProvider{})
}

type fileProvider struct {
	pb.UnimplementedProviderServer
	// root is the directory relative paths resolve against (the "root"
	// provider setting); empty means the project directory.
	root string
}

// inputs are a file resource's settings, as its Pkl properties emit them.
type inputs struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

// fileSchema is File.pkl, which Picklr serves as picklr:/plugins/file.pkl.
// In the repository it imports the base schema by a relative path (so the
// plain pkl CLI can evaluate the example); served, it imports Picklr's
// embedded copy.
//
//go:embed File.pkl
var fileSchema string

func (p *fileProvider) GetSchema(context.Context, *pb.GetSchemaRequest) (*pb.GetSchemaResponse, error) {
	schema := strings.ReplaceAll(fileSchema, `"../../pkg/schemas/Resource.pkl"`, `"picklr:/Resource.pkl"`)
	return &pb.GetSchemaResponse{PklSchema: schema}, nil
}

func (p *fileProvider) Configure(_ context.Context, req *pb.ConfigureRequest) (*pb.ConfigureResponse, error) {
	var cfg struct {
		Root string `json:"root"`
	}
	if err := json.Unmarshal(req.ConfigJson, &cfg); err != nil {
		return nil, fmt.Errorf("invalid settings: %w", err)
	}
	p.root = cfg.Root
	return &pb.ConfigureResponse{}, nil
}

func (p *fileProvider) resolve(path string) string {
	if filepath.IsAbs(path) || p.root == "" {
		return path
	}
	return filepath.Join(p.root, path)
}

func decode(data []byte) (inputs, error) {
	var in inputs
	if len(data) == 0 {
		return in, nil
	}
	err := json.Unmarshal(data, &in)
	return in, err
}

func (p *fileProvider) Plan(_ context.Context, req *pb.PlanRequest) (*pb.PlanResponse, error) {
	if req.Type != "file" {
		return nil, fmt.Errorf("unknown resource type %s", req.Type)
	}
	desired, err := decode(req.DesiredConfigJson)
	if err != nil {
		return nil, err
	}
	if len(req.PriorStateJson) == 0 {
		return &pb.PlanResponse{Action: pb.PlanResponse_CREATE}, nil
	}
	prior, err := decode(req.PriorInputsJson)
	if err != nil {
		return nil, err
	}
	switch {
	case desired.Path != prior.Path:
		// A file can't move in place: write the new one, remove the old.
		return &pb.PlanResponse{Action: pb.PlanResponse_REPLACE, ChangedAttributes: []string{"path"}, RequiresReplace: []string{"path"}}, nil
	case desired.Content != prior.Content:
		return &pb.PlanResponse{Action: pb.PlanResponse_UPDATE, ChangedAttributes: []string{"content"}}, nil
	}
	return &pb.PlanResponse{Action: pb.PlanResponse_NOOP}, nil
}

func (p *fileProvider) Apply(_ context.Context, req *pb.ApplyRequest) (*pb.ApplyResponse, error) {
	in, err := decode(req.DesiredConfigJson)
	if err != nil {
		return nil, err
	}
	path := p.resolve(in.Path)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, []byte(in.Content), 0o644); err != nil {
		return nil, err
	}
	return &pb.ApplyResponse{NewStateJson: outputs(in.Path, in.Content)}, nil
}

// outputs are what state records: the path is the ID, and sha256 lets other
// resources depend on the content.
func outputs(path, content string) []byte {
	sum := sha256.Sum256([]byte(content))
	data, _ := json.Marshal(map[string]any{
		"id":      path,
		"path":    path,
		"content": content,
		"sha256":  hex.EncodeToString(sum[:]),
	})
	return data
}

func (p *fileProvider) Read(_ context.Context, req *pb.ReadRequest) (*pb.ReadResponse, error) {
	in, err := decode(req.CurrentInputsJson)
	if err != nil {
		return nil, err
	}
	if in.Path == "" {
		in.Path = req.Id // an import: the ID is the path
	}
	data, err := os.ReadFile(p.resolve(in.Path))
	if errors.Is(err, os.ErrNotExist) {
		return &pb.ReadResponse{Exists: false}, nil
	}
	if err != nil {
		return nil, err
	}
	// Report the live content as an input, so an edit outside Picklr shows
	// as drift and the next plan writes the configured content back.
	live, _ := json.Marshal(inputs{Path: in.Path, Content: string(data)})
	return &pb.ReadResponse{Exists: true, NewStateJson: outputs(in.Path, string(data)), NewInputsJson: live}, nil
}

func (p *fileProvider) Delete(_ context.Context, req *pb.DeleteRequest) (*pb.DeleteResponse, error) {
	var st struct {
		Path string `json:"path"`
	}
	if len(req.CurrentStateJson) > 0 {
		if err := json.Unmarshal(req.CurrentStateJson, &st); err != nil {
			return nil, err
		}
	}
	if st.Path == "" {
		st.Path = req.Id
	}
	if err := os.Remove(p.resolve(st.Path)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return &pb.DeleteResponse{}, nil
}

func (p *fileProvider) ReadData(_ context.Context, req *pb.ReadDataRequest) (*pb.ReadDataResponse, error) {
	if req.Type != "file_data" {
		return nil, fmt.Errorf("unknown data source type %s", req.Type)
	}
	var cfg struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal(req.ConfigJson, &cfg); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(p.resolve(cfg.Path))
	if err != nil {
		return nil, err
	}
	return &pb.ReadDataResponse{StateJson: outputs(cfg.Path, string(data))}, nil
}
