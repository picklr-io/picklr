package ir

// Plan represents a calculated execution plan.
type Plan struct {
	Metadata  *PlanMetadata     `pkl:"metadata" json:"metadata"`
	Changes   []*ResourceChange `pkl:"changes" json:"changes"`
	Summary   *PlanSummary      `pkl:"summary" json:"summary"`
	Outputs   map[string]any    `pkl:"outputs" json:"outputs,omitempty"`
	Providers map[string]any    `pkl:"providers" json:"providers,omitempty"`
	// SensitiveOutputs names outputs whose values are masked in output.
	SensitiveOutputs []string `pkl:"sensitiveOutputs" json:"sensitive_outputs,omitempty"`
	// Moves are moved entries applied to state before planning; apply
	// makes them in state too.
	Moves []*Move `pkl:"moves" json:"moves,omitempty"`
	// Forget lists resources apply drops from state without destroying
	// them (removed entries).
	Forget []string `pkl:"forget" json:"forget,omitempty"`
	// Imports are resources apply imports into state before applying the
	// changes; the changes were planned against the imported state.
	Imports []*PlannedImport `pkl:"imports" json:"imports,omitempty"`
	// OutputChanges lists the outputs apply will add, change or remove.
	OutputChanges []*OutputChange `pkl:"outputChanges" json:"output_changes,omitempty"`
	// Protect lists resources whose recorded preventDestroy setting apply
	// changes.
	Protect []*ProtectChange `pkl:"protect" json:"protect,omitempty"`
	// Data holds what each data source read while planning; apply records
	// it in state.
	Data []*DataRead `pkl:"data" json:"data,omitempty"`
	// RefreshOnly marks a plan that changes no resources: applying it
	// records RefreshedState, what reading every resource found.
	RefreshOnly    bool   `pkl:"refreshOnly" json:"refresh_only,omitempty"`
	RefreshedState *State `pkl:"refreshedState" json:"refreshed_state,omitempty"`
	// Checks are the configuration's checks, which apply tests against the
	// new state; CheckResults is what testing them against the planning
	// state found.
	Checks       []*Check       `pkl:"checks" json:"checks,omitempty"`
	CheckResults []*CheckResult `pkl:"-" json:"check_results,omitempty"`
	// Drifted lists the addresses a refresh-only plan found changed.
	Drifted []string `pkl:"drifted" json:"drifted,omitempty"`
}

// DataRead is a data source and what reading it found.
type DataRead struct {
	Address  string         `pkl:"address" json:"address"`
	Resource *Resource      `pkl:"resource" json:"resource"`
	Outputs  map[string]any `pkl:"outputs" json:"outputs"`
}

// ProtectChange records a resource's new preventDestroy setting.
type ProtectChange struct {
	Address        string `pkl:"address" json:"address"`
	PreventDestroy bool   `pkl:"preventDestroy" json:"prevent_destroy"`
}

// HasChanges reports whether applying the plan changes anything,
// including state-only changes such as moves.
func (p *Plan) HasChanges() bool {
	return len(p.Changes) > 0 || len(p.Moves) > 0 || len(p.Forget) > 0 || len(p.Imports) > 0 || len(p.OutputChanges) > 0 || len(p.Protect) > 0 || len(p.Drifted) > 0
}

type PlanMetadata struct {
	Timestamp      string  `pkl:"timestamp" json:"timestamp"`
	ConfigHash     string  `pkl:"configHash" json:"config_hash,omitempty"`
	PriorStateHash *string `pkl:"priorStateHash" json:"prior_state_hash,omitempty"`
	// StateLineage and StateSerial identify the state the plan was made against,
	// so a saved plan can be rejected once that state has moved on.
	StateLineage string `pkl:"stateLineage" json:"state_lineage,omitempty"`
	StateSerial  *int   `pkl:"stateSerial" json:"state_serial,omitempty"`
}

type ResourceChange struct {
	Address string                   `pkl:"address" json:"address"`
	Action  string                   `pkl:"action" json:"action"` // "create", "update", "delete", "replace", "noop"
	Desired *Resource                `pkl:"resource" json:"resource,omitempty"`
	Prior   *Resource                `pkl:"prior" json:"prior,omitempty"`
	Diff    map[string]*PropertyDiff `pkl:"diff" json:"diff,omitempty"`
	// TriggeredBy names the changing resources that replace this one
	// (lifecycle.replaceTriggeredBy).
	TriggeredBy []string `pkl:"triggeredBy" json:"triggered_by,omitempty"`
}

type PropertyDiff struct {
	Before            any    `pkl:"before" json:"before,omitempty"`
	After             any    `pkl:"after" json:"after,omitempty"`
	Sensitive         bool   `pkl:"sensitive" json:"sensitive,omitempty"`
	ForcesReplacement bool   `pkl:"forcesReplacement" json:"forces_replacement,omitempty"`
	Action            string `pkl:"action" json:"action"` // "create", "update", "delete", "noop"
}

type PlanSummary struct {
	Create  int `pkl:"create" json:"create"`
	Update  int `pkl:"update" json:"update"`
	Delete  int `pkl:"delete" json:"delete"`
	Replace int `pkl:"replace" json:"replace"`
	NoOp    int `pkl:"noop" json:"noop"`
	// Read counts data sources read during apply (READ changes).
	Read int `pkl:"read" json:"read"`
}

// PlannedImport is an imports entry a plan will make: the resource as
// configured, and the cloud ID to import it by.
type PlannedImport struct {
	ID       string    `pkl:"id" json:"id"`
	Resource *Resource `pkl:"resource" json:"resource"`
}

// Address returns the imported resource's address.
func (i *PlannedImport) Address() string {
	return i.Resource.Type + "." + i.Resource.Name
}

// OutputChange is an output a plan adds ("create"), changes ("update") or
// removes ("delete").
type OutputChange struct {
	Name      string `pkl:"name" json:"name"`
	Action    string `pkl:"action" json:"action"`
	Before    any    `pkl:"before" json:"before,omitempty"`
	After     any    `pkl:"after" json:"after,omitempty"`
	Sensitive bool   `pkl:"sensitive" json:"sensitive,omitempty"`
}
