package ir

import "strings"

// Resource represents a single managed resource.
type Resource struct {
	Type     string `pkl:"resourceType" json:"type"` // e.g., "aws:S3.Bucket"
	Name     string `pkl:"name" json:"name"`
	Provider string `pkl:"provider" json:"provider"`
	// ProviderAlias names another configuration of the provider. The
	// evaluator folds it into Provider ("aws.west"; see ProviderName), so
	// the rest of Picklr deals in provider configuration names.
	ProviderAlias string         `pkl:"providerAlias" json:"provider_alias,omitempty"`
	Lifecycle     *Lifecycle     `pkl:"lifecycle" json:"lifecycle,omitempty"`
	DependsOn     []string       `pkl:"dependsOn" json:"depends_on,omitempty"`
	Properties    map[string]any `pkl:"properties" json:"properties"`      // Dynamic properties
	Count         int            `pkl:"count" json:"count,omitempty"`      // Create N instances
	ForEach       map[string]any `pkl:"forEach" json:"for_each,omitempty"` // Create instance per key
	Timeout       string         `pkl:"timeout" json:"timeout,omitempty"`  // Per-resource timeout (e.g. "30m")
	// SensitiveProperties names properties whose values are masked wherever
	// Picklr prints them.
	SensitiveProperties []string `pkl:"sensitiveProperties" json:"sensitive_properties,omitempty"`
}

type Lifecycle struct {
	CreateBeforeDestroy bool     `pkl:"createBeforeDestroy"`
	PreventDestroy      bool     `pkl:"preventDestroy"`
	IgnoreChanges       []string `pkl:"ignoreChanges"`
	// ReplaceTriggeredBy names resources (addresses or ptr:// references)
	// whose changes replace this resource.
	ReplaceTriggeredBy []string `pkl:"replaceTriggeredBy"`
	// Postconditions are tested against the resource's attributes after
	// it is created or updated; a failure fails the resource.
	Postconditions []*Postcondition `pkl:"postconditions"`
}

// Postcondition is what one of a resource's attributes must be after
// apply.
type Postcondition struct {
	Attribute string `pkl:"attribute" json:"attribute"`
	Condition
}

// ProviderName returns the configuration name of provider with an alias:
// "aws" and "west" give "aws.west"; no alias gives provider.
func ProviderName(provider, alias string) string {
	if alias == "" || strings.Contains(provider, ".") {
		return provider
	}
	return provider + "." + alias
}

// BaseProvider returns the provider a configuration name belongs to:
// "aws.west" gives "aws".
func BaseProvider(name string) string {
	base, _, _ := strings.Cut(name, ".")
	return base
}
