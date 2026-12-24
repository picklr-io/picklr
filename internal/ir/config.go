package ir

// Config represents the top-level configuration.
type Config struct {
	Resources []*Resource `pkl:"resources"`
	// Data lists data sources: read-only lookups resources can reference.
	Data    []*Resource    `pkl:"data"`
	Outputs map[string]any `pkl:"outputs"`
	// RequiredVersion constrains the Picklr versions that may load the
	// configuration.
	RequiredVersion *string `pkl:"requiredVersion"`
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
	// Imports lists configured resources to import instead of creating.
	Imports []*Import `pkl:"imports"`
}

// Move records that the resource at From is now configured at To.
// Import is an imports entry: the configured resource at To is an existing
// one, with the given cloud ID.
type Import struct {
	To string `pkl:"to" json:"to"`
	ID string `pkl:"id" json:"id"`
}

type Move struct {
	From string `pkl:"from" json:"from"`
	To   string `pkl:"to" json:"to"`
}
