package ir

// State represents the persistent state.
type State struct {
	Version   int              `pkl:"version" json:"version"`
	Serial    int              `pkl:"serial" json:"serial"`
	Lineage   string           `pkl:"lineage" json:"lineage"`
	Resources []*ResourceState `pkl:"resources" json:"resources"`
	// Data holds what each data source read at the last apply.
	Data      []*ResourceState `pkl:"data" json:"data"`
	Outputs   map[string]any   `pkl:"outputs" json:"outputs"`
	Providers map[string]any   `pkl:"providers" json:"providers"`
	// SensitiveOutputs names outputs whose values are masked in output.
	SensitiveOutputs []string `pkl:"sensitiveOutputs" json:"sensitive_outputs,omitempty"`
}

type ResourceState struct {
	Type         string         `pkl:"type" json:"type"`
	Name         string         `pkl:"name" json:"name"`
	Provider     string         `pkl:"provider" json:"provider"`
	Inputs       map[string]any `pkl:"inputs" json:"inputs"` // User provided
	InputsHash   string         `pkl:"inputsHash" json:"inputs_hash"`
	Outputs      map[string]any `pkl:"outputs" json:"outputs"` // Provider returned
	Dependencies []string       `pkl:"dependencies" json:"dependencies,omitempty"`
	Sensitive    []string       `pkl:"sensitive" json:"sensitive,omitempty"` // Input names whose values are masked in output
	// PreventDestroy records lifecycle.preventDestroy from the last apply.
	PreventDestroy bool `pkl:"preventDestroy" json:"prevent_destroy,omitempty"`
}
