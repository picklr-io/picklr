package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/picklr-io/picklr/internal/engine"
	"github.com/picklr-io/picklr/internal/eval"
	"github.com/picklr-io/picklr/internal/ir"
	"github.com/spf13/cobra"
)

var graphJSON bool

var graphCmd = &cobra.Command{
	Use:   "graph [path]",
	Short: "Output the dependency graph in DOT format",
	Long: `Generates a visual representation of the resource dependency graph
in Graphviz DOT format. Pipe the output to 'dot' to generate an image:

  picklr graph | dot -Tpng > graph.png

With --json it prints nodes, edges and creation order as JSON instead.`,
	RunE: runGraph,
}

func init() {
	graphCmd.Flags().BoolVar(&graphJSON, "json", false, "Print nodes, edges and creation order as JSON")
}

type graphNode struct {
	Address  string `json:"address"`
	Type     string `json:"type"`
	Name     string `json:"name"`
	Provider string `json:"provider"`
	Mode     string `json:"mode"` // "resource" or "data"
}

type graphEdge struct {
	From string `json:"from"` // the dependent
	To   string `json:"to"`   // what it depends on
	Kind string `json:"kind"` // reference, dependsOn or replaceTriggeredBy
}

type graphDoc struct {
	Nodes []graphNode `json:"nodes"`
	Edges []graphEdge `json:"edges"`
	// Order is the creation order; destroy runs it backwards.
	Order []string `json:"order"`
}

func runGraph(cmd *cobra.Command, args []string) error {
	wd, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("failed to get working directory: %w", err)
	}
	entryPoint := "main.pkl"

	if len(args) > 0 {
		absPath, err := filepath.Abs(args[0])
		if err != nil {
			return fmt.Errorf("failed to resolve path %s: %w", args[0], err)
		}
		info, err := os.Stat(absPath)
		if err != nil {
			return fmt.Errorf("failed to stat path %s: %w", args[0], err)
		}
		if info.IsDir() {
			wd = absPath
		} else {
			wd = filepath.Dir(absPath)
			entryPoint = filepath.Base(absPath)
		}
	}

	ctx := cmd.Context()
	evaluator := eval.NewEvaluator(wd)

	cfg, err := evaluator.LoadConfig(ctx, entryPoint, externalProps)
	if err != nil {
		return fmt.Errorf("failed to load config: %w", err)
	}

	resources := engine.ExpandForEach(cfg.Resources)
	all := append(append([]*ir.Resource(nil), resources...), cfg.Data...)
	dag, err := engine.BuildDAG(all)
	if err != nil {
		return fmt.Errorf("failed to build graph: %w", err)
	}

	if graphJSON {
		doc := graphDoc{Nodes: []graphNode{}, Edges: []graphEdge{}, Order: dag.CreationOrder()}
		for i, res := range all {
			mode := "resource"
			if i >= len(resources) {
				mode = "data"
			}
			addr := engine.ResourceAddrPublic(res)
			doc.Nodes = append(doc.Nodes, graphNode{Address: addr, Type: res.Type, Name: res.Name, Provider: res.Provider, Mode: mode})
			for _, dep := range dag.Dependencies(addr) {
				doc.Edges = append(doc.Edges, graphEdge{From: addr, To: dep, Kind: dag.EdgeKind(addr, dep)})
			}
		}
		data, err := json.MarshalIndent(doc, "", "  ")
		if err != nil {
			return err
		}
		fmt.Fprintln(cliOutput(), string(data))
		return nil
	}

	// Output DOT format
	fmt.Println("digraph picklr {")
	fmt.Println("  rankdir = \"BT\";")
	fmt.Println("  node [shape = rect];")
	fmt.Println()

	for _, res := range all {
		addr := engine.ResourceAddrPublic(res)
		fmt.Printf("  %q;\n", addr)
	}
	fmt.Println()

	// Output edges from the DAG
	for _, res := range all {
		addr := engine.ResourceAddrPublic(res)
		deps := dag.Dependencies(addr)
		for _, dep := range deps {
			fmt.Printf("  %q -> %q;\n", addr, dep)
		}
	}

	fmt.Println("}")
	return nil
}
