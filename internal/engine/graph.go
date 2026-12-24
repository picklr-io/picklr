package engine

import (
	"fmt"
	"sort"
	"strings"

	"github.com/picklr-io/picklr/internal/ir"
)

// DAG represents a directed acyclic graph of resources for dependency ordering.
type DAG struct {
	nodes    map[string]*dagNode
	order    []string // topological order (creation order)
	revOrder []string // reverse topological order (destruction order)
	// triggers maps a resource to the resources that replace it when they
	// change (lifecycle.replaceTriggeredBy), resolved to addresses.
	triggers map[string][]string
	// dependsOn maps a resource to its explicit dependsOn entries, resolved
	// to addresses.
	dependsOn map[string][]string
}

type dagNode struct {
	addr     string
	edges    []string // resources this node depends on
	revEdges []string // resources that depend on this node
}

// BuildDAG constructs a dependency graph from resources.
// It resolves both explicit DependsOn and implicit ptr:// references.
func BuildDAG(resources []*ir.Resource) (*DAG, error) {
	dag := &DAG{
		nodes:     make(map[string]*dagNode),
		triggers:  make(map[string][]string),
		dependsOn: make(map[string][]string),
	}

	// Build address map for lookups
	addrMap := make(map[string]*ir.Resource)
	for _, res := range resources {
		addr := resourceAddr(res)
		addrMap[addr] = res
		dag.nodes[addr] = &dagNode{addr: addr}
	}

	// Index resources by bare name so dependsOn may use "name" as well as "type.name".
	byName := make(map[string][]string)
	for _, res := range resources {
		byName[res.Name] = append(byName[res.Name], resourceAddr(res))
	}

	// Build edges from DependsOn and ptr:// references
	for _, res := range resources {
		addr := resourceAddr(res)
		node := dag.nodes[addr]

		// Explicit DependsOn
		for _, dep := range res.DependsOn {
			resolved, err := resolveDependsOn(dep, dag.nodes, byName)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", addr, err)
			}
			node.addEdge(resolved)
			dag.dependsOn[addr] = append(dag.dependsOn[addr], resolved)
		}

		// Triggers are planned first, like dependencies.
		if res.Lifecycle != nil {
			for _, trigger := range res.Lifecycle.ReplaceTriggeredBy {
				target := trigger
				if strings.HasPrefix(trigger, "ptr://") {
					target = ptrRefToAddr(trigger)
				}
				resolved, err := resolveDependsOn(target, dag.nodes, byName)
				if err != nil {
					return nil, fmt.Errorf("%s: replaceTriggeredBy %q: no such resource in the configuration", addr, trigger)
				}
				if resolved == addr {
					return nil, fmt.Errorf("%s: replaceTriggeredBy names the resource itself", addr)
				}
				node.addEdge(resolved)
				dag.triggers[addr] = append(dag.triggers[addr], resolved)
			}
		}

		// Implicit ptr:// references in properties
		for _, ref := range extractPtrRefs(res.Properties) {
			depAddr := ptrRefToAddr(ref)
			if depAddr == "" {
				continue
			}
			if _, ok := dag.nodes[depAddr]; !ok {
				return nil, fmt.Errorf("%s references unknown resource %s (in %s)", addr, depAddr, ref)
			}
			node.addEdge(depAddr)
		}
	}

	// Build reverse edges
	for addr, node := range dag.nodes {
		for _, dep := range node.edges {
			dag.nodes[dep].revEdges = append(dag.nodes[dep].revEdges, addr)
		}
	}

	// Topological sort (Kahn's algorithm)
	order, err := dag.topoSort()
	if err != nil {
		return nil, err
	}
	dag.order = order

	// Reverse order for destruction
	dag.revOrder = make([]string, len(order))
	for i, addr := range order {
		dag.revOrder[len(order)-1-i] = addr
	}

	return dag, nil
}

// BuildDAGFromState constructs a dependency graph from state resources (for destroy).
func BuildDAGFromState(resources []*ir.ResourceState) (*DAG, error) {
	dag := &DAG{
		nodes: make(map[string]*dagNode),
	}

	for _, res := range resources {
		addr := fmt.Sprintf("%s.%s", res.Type, res.Name)
		dag.nodes[addr] = &dagNode{addr: addr}

		// Build edges from Dependencies field
		for _, dep := range res.Dependencies {
			dag.nodes[addr] = &dagNode{addr: addr}
			dag.nodes[addr].edges = append(dag.nodes[addr].edges, dep)
		}
	}

	// Ensure all dependency nodes exist
	for _, node := range dag.nodes {
		for _, dep := range node.edges {
			if _, ok := dag.nodes[dep]; !ok {
				dag.nodes[dep] = &dagNode{addr: dep}
			}
		}
	}

	// Build reverse edges
	for addr, node := range dag.nodes {
		for _, dep := range node.edges {
			dag.nodes[dep].revEdges = append(dag.nodes[dep].revEdges, addr)
		}
	}

	order, err := dag.topoSort()
	if err != nil {
		return nil, err
	}
	dag.order = order

	dag.revOrder = make([]string, len(order))
	for i, addr := range order {
		dag.revOrder[len(order)-1-i] = addr
	}

	return dag, nil
}

// CreationOrder returns resources in dependency-respecting creation order.
func (d *DAG) CreationOrder() []string {
	return d.order
}

// DestructionOrder returns resources in reverse dependency order (safe for deletion).
func (d *DAG) DestructionOrder() []string {
	return d.revOrder
}

// topoSort performs Kahn's algorithm for topological sorting. Ties are broken
// alphabetically so plans and applies are deterministic.
func (d *DAG) topoSort() ([]string, error) {
	inDegree := make(map[string]int, len(d.nodes))
	var ready []string
	for addr, node := range d.nodes {
		n := 0
		for _, dep := range node.edges {
			if _, ok := d.nodes[dep]; ok {
				n++
			}
		}
		inDegree[addr] = n
		if n == 0 {
			ready = append(ready, addr)
		}
	}
	sort.Strings(ready)

	sorted := make([]string, 0, len(d.nodes))
	for len(ready) > 0 {
		node := ready[0]
		ready = ready[1:]
		sorted = append(sorted, node)

		var next []string
		for _, dependent := range d.nodes[node].revEdges {
			inDegree[dependent]--
			if inDegree[dependent] == 0 {
				next = append(next, dependent)
			}
		}
		if len(next) > 0 {
			ready = append(ready, next...)
			sort.Strings(ready)
		}
	}

	if len(sorted) != len(d.nodes) {
		var cyclic []string
		for addr, deg := range inDegree {
			if deg > 0 {
				cyclic = append(cyclic, addr)
			}
		}
		sort.Strings(cyclic)
		return nil, fmt.Errorf("dependency cycle detected among: %s", strings.Join(cyclic, ", "))
	}

	return sorted, nil
}

// addEdge records a dependency once.
func (n *dagNode) addEdge(dep string) {
	for _, e := range n.edges {
		if e == dep {
			return
		}
	}
	n.edges = append(n.edges, dep)
}

// ResourceDependencies returns the addresses a resource depends on, from both
// dependsOn and ptr:// references, sorted and de-duplicated.
func ResourceDependencies(res *ir.Resource) []string {
	seen := map[string]bool{}
	for _, dep := range res.DependsOn {
		seen[dep] = true
	}
	for _, ref := range extractPtrRefs(res.Properties) {
		if addr := ptrRefToAddr(ref); addr != "" {
			seen[addr] = true
		}
	}
	out := make([]string, 0, len(seen))
	for dep := range seen {
		out = append(out, dep)
	}
	sort.Strings(out)
	return out
}

// ResourceAddrPublic returns the address of a resource (type.name). Exported for CLI use.
func ResourceAddrPublic(res *ir.Resource) string {
	return resourceAddr(res)
}

// Dependencies returns the list of direct dependencies for a given address.
func (d *DAG) Dependencies(addr string) []string {
	if node, ok := d.nodes[addr]; ok {
		return node.edges
	}
	return nil
}

// TransitiveDeps returns all transitive dependencies of a given address.
func (d *DAG) TransitiveDeps(addr string) []string {
	visited := make(map[string]bool)
	d.collectDeps(addr, visited)
	delete(visited, addr) // Don't include self
	result := make([]string, 0, len(visited))
	for dep := range visited {
		result = append(result, dep)
	}
	return result
}

func (d *DAG) collectDeps(addr string, visited map[string]bool) {
	if visited[addr] {
		return
	}
	visited[addr] = true
	if node, ok := d.nodes[addr]; ok {
		for _, dep := range node.edges {
			d.collectDeps(dep, visited)
		}
	}
}

// resourceAddr returns the address of a resource (type.name).
func resourceAddr(res *ir.Resource) string {
	t := res.Type
	if t == "" {
		t = "null_resource"
	}
	return fmt.Sprintf("%s.%s", t, res.Name)
}

// extractPtrRefs extracts all ptr:// references from a property value.
func extractPtrRefs(v any) []string {
	var refs []string
	switch val := v.(type) {
	case string:
		if strings.HasPrefix(val, "ptr://") {
			refs = append(refs, val)
		}
	case map[string]any:
		for _, v := range val {
			refs = append(refs, extractPtrRefs(v)...)
		}
	case map[any]any:
		for _, v := range val {
			refs = append(refs, extractPtrRefs(v)...)
		}
	case []any:
		for _, v := range val {
			refs = append(refs, extractPtrRefs(v)...)
		}
	}
	return refs
}

// ptrRefToAddr converts a ptr:// reference to a resource address.
// ptr://aws:EC2.Vpc/my-vpc/id -> aws:EC2.Vpc.my-vpc
func ptrRefToAddr(ref string) string {
	if !strings.HasPrefix(ref, "ptr://") {
		return ""
	}
	path := ref[6:] // Remove ptr://
	// Format: provider:Type/name/attribute
	// We need provider:Type.name as the address

	// Find the last slash (attribute) and second-to-last (name)
	parts := strings.SplitN(path, "/", 3)
	if len(parts) < 2 {
		return ""
	}
	// parts[0] = "aws:EC2.Vpc", parts[1] = "my-vpc", parts[2] = "id" (optional)
	return fmt.Sprintf("%s.%s", parts[0], parts[1])
}

// resolveDependsOn maps a dependsOn entry to a resource address. Entries may be
// a full address ("docker_container.db") or, when unambiguous, a bare name ("db").
func resolveDependsOn(dep string, nodes map[string]*dagNode, byName map[string][]string) (string, error) {
	if _, ok := nodes[dep]; ok {
		return dep, nil
	}
	switch matches := byName[dep]; len(matches) {
	case 1:
		return matches[0], nil
	case 0:
		return "", fmt.Errorf("depends on unknown resource %s", dep)
	default:
		sorted := append([]string(nil), matches...)
		sort.Strings(sorted)
		return "", fmt.Errorf("dependsOn %q is ambiguous; use one of: %s", dep, strings.Join(sorted, ", "))
	}
}

// EdgeKind says why addr depends on dep: "dependsOn" for an explicit
// dependsOn entry, "replaceTriggeredBy" for a lifecycle trigger, and
// "reference" for a ptr:// reference.
func (d *DAG) EdgeKind(addr, dep string) string {
	for _, t := range d.dependsOn[addr] {
		if t == dep {
			return "dependsOn"
		}
	}
	for _, t := range d.triggers[addr] {
		if t == dep {
			return "replaceTriggeredBy"
		}
	}
	return "reference"
}
