package ir

// State represents the persistent state.
type State struct {
	Version   int              `pkl:"version"`
	Serial    int              `pkl:"serial"`
	Lineage   string           `pkl:"lineage"`
	Resources []*ResourceState `pkl:"resources"`
	// Data holds what each data source read at the last apply.
	Data      []*ResourceState `pkl:"data"`
	Outputs   map[string]any   `pkl:"outputs"`
	Providers map[string]any   `pkl:"providers"`
	// SensitiveOutputs names outputs whose values are masked in output.
	SensitiveOutputs []string `pkl:"sensitiveOutputs"`
}

type ResourceState struct {
	Type         string         `pkl:"type"`
	Name         string         `pkl:"name"`
	Provider     string         `pkl:"provider"`
	Inputs       map[string]any `pkl:"inputs"` // User provided
	InputsHash   string         `pkl:"inputsHash"`
	Outputs      map[string]any `pkl:"outputs"` // Provider returned
	Dependencies []string       `pkl:"dependencies"`
	Sensitive    []string       `pkl:"sensitive"` // Input names whose values are masked in output
	// PreventDestroy records lifecycle.preventDestroy from the last apply.
	PreventDestroy bool `pkl:"preventDestroy"`
}
