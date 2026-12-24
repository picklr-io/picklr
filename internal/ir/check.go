package ir

// Check is a Config.pkl checks entry: a named assertion about a value,
// usually a ptr:// reference to a resource attribute, tested after plan and
// apply.
type Check struct {
	Name  string `pkl:"name" json:"name"`
	Value any    `pkl:"value" json:"value"`
	Condition
}

// Condition is what a check or postcondition expects of a value. With no
// expectation set, the value must be set and non-empty; otherwise every
// one that is set must hold.
type Condition struct {
	Equals    any     `pkl:"equals" json:"equals,omitempty"`
	NotEquals any     `pkl:"notEquals" json:"not_equals,omitempty"`
	Matches   *string `pkl:"matches" json:"matches,omitempty"`
	OneOf     []any   `pkl:"oneOf" json:"one_of,omitempty"`
	Message   *string `pkl:"message" json:"message,omitempty"`
}

// CheckResult is the outcome of testing a check.
type CheckResult struct {
	Name string `json:"name"`
	// Status is "pass", "fail" or "unknown" (the value isn't known yet,
	// e.g. it refers to a resource the plan creates).
	Status  string `json:"status"`
	Value   any    `json:"value,omitempty"`
	Message string `json:"message,omitempty"`
}
