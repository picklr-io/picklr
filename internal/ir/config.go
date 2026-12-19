package ir

// Config represents the top-level configuration.
type Config struct {
	Resources []*Resource    `pkl:"resources"`
	Outputs   map[string]any `pkl:"outputs"`
	Providers map[string]any `pkl:"providers"`
	// StateBackend selects where state is kept ("type" plus backend
	// settings); nil means the local file.
	StateBackend map[string]string `pkl:"stateBackend"`
}
