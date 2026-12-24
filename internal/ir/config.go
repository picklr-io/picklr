package ir

// Config represents the top-level configuration.
type Config struct {
	Resources []*Resource    `pkl:"resources"`
	Outputs   map[string]any `pkl:"outputs"`
	// SensitiveOutputs names outputs whose values are masked in output.
	SensitiveOutputs []string       `pkl:"sensitiveOutputs"`
	Providers        map[string]any `pkl:"providers"`
	// StateBackend selects where state is kept ("type" plus backend
	// settings); nil means the local file.
	StateBackend map[string]string `pkl:"stateBackend"`
	// Moved lists resources the configuration now names differently.
	Moved []*Move `pkl:"moved"`
	// Removed lists addresses to drop from state without destroying them.
	Removed []string `pkl:"removed"`
}

// Move records that the resource at From is now configured at To.
type Move struct {
	From string `pkl:"from" json:"from"`
	To   string `pkl:"to" json:"to"`
}
