package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/picklr-io/picklr/internal/engine"
	"github.com/picklr-io/picklr/internal/ir"
)

// eventStream writes apply and destroy progress as JSON lines
// (--json-events): one object per line, so a wrapper can follow a long run.
// Every line has a "type": "start", "resource" (one per resource event) and
// a closing "result". Resources are applied concurrently, so writes are
// serialized.
type eventStream struct {
	mu sync.Mutex
	w  io.Writer
}

// jsonEvents is set while apply or destroy runs with --json-events; result
// output goes through it instead of the indented --json document.
var jsonEvents *eventStream

func newEventStream(w io.Writer) *eventStream {
	return &eventStream{w: w}
}

func (s *eventStream) emit(v map[string]any) {
	v["timestamp"] = time.Now().UTC().Format(time.RFC3339Nano)
	data, err := json.Marshal(v)
	if err != nil {
		data, _ = json.Marshal(map[string]any{"type": "error", "message": err.Error()})
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	fmt.Fprintln(s.w, string(data))
}

// start announces the run: the command and how many changes it will make.
func (s *eventStream) start(command string, plan *ir.Plan) {
	s.emit(map[string]any{
		"type":           "start",
		"format_version": jsonFormatVersion,
		"command":        command,
		"changes":        len(plan.Changes),
		"imports":        len(plan.Imports),
		"summary":        planSummaryMap(plan),
	})
}

// resource records one resource event. Errors are provider messages; inputs
// and outputs are never included, so sensitive values can't leak.
func (s *eventStream) resource(event engine.ApplyEvent) {
	v := map[string]any{
		"type":    "resource",
		"address": event.Address,
		"action":  event.Action,
		"status":  event.Status,
	}
	if event.Status != "started" {
		v["duration_ms"] = event.Duration.Milliseconds()
	}
	if event.Error != nil {
		v["error"] = event.Error.Error()
	}
	s.emit(v)
}

// result closes the stream. A failed run has status "failed" and the error;
// the resource events before it say what was changed.
func (s *eventStream) result(plan *ir.Plan, state *ir.State, runErr error) {
	v := map[string]any{
		"type":    "result",
		"status":  "succeeded",
		"summary": planSummaryMap(plan),
	}
	if state != nil {
		v["outputs"] = maskValues(state.Outputs, state.SensitiveOutputs)
		v["resources"] = len(state.Resources)
		if plan != nil && runErr == nil {
			if checks := engine.EvaluateChecks(plan.Checks, state, nil); len(checks) > 0 {
				v["checks"] = checks
			}
		}
	}
	if runErr != nil {
		v["status"] = "failed"
		v["error"] = runErr.Error()
	}
	s.emit(v)
}

func planSummaryMap(plan *ir.Plan) map[string]int {
	if plan == nil || plan.Summary == nil {
		return map[string]int{}
	}
	return map[string]int{
		"create":  plan.Summary.Create,
		"update":  plan.Summary.Update,
		"delete":  plan.Summary.Delete,
		"replace": plan.Summary.Replace,
		"read":    plan.Summary.Read,
	}
}

// startJSONEvents checks --json-events against --json and turns on quiet
// output; the returned function restores the flags.
func startJSONEvents(enabled bool, jsonFlag *bool) (func(), error) {
	if !enabled {
		return func() {}, nil
	}
	if *jsonFlag {
		return nil, fmt.Errorf("--json and --json-events can't be used together")
	}
	*jsonFlag = true
	jsonEvents = newEventStream(cliOutput())
	return func() {
		*jsonFlag = false
		jsonEvents = nil
	}, nil
}

// changeLog records how each resource of a --json run ended, so a failed
// run can report what it changed before the failure.
type changeLog struct {
	mu      sync.Mutex
	changes []map[string]any
}

func (l *changeLog) record(event engine.ApplyEvent) {
	if event.Status == "started" {
		return
	}
	c := map[string]any{
		"address":     event.Address,
		"action":      event.Action,
		"status":      event.Status,
		"duration_ms": event.Duration.Milliseconds(),
	}
	if event.Error != nil {
		c["error"] = event.Error.Error()
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.changes = append(l.changes, c)
}

// renderFailedResultJSON prints a failed apply or destroy as JSON: the
// error, the resources that completed or failed, and the state written.
func renderFailedResultJSON(plan *ir.Plan, state *ir.State, log *changeLog, runErr error, w io.Writer) {
	log.mu.Lock()
	changes := append([]map[string]any{}, log.changes...)
	log.mu.Unlock()
	result := map[string]any{
		"status":    "failed",
		"error":     runErr.Error(),
		"summary":   planSummaryMap(plan),
		"changes":   changes,
		"outputs":   maskValues(state.Outputs, state.SensitiveOutputs),
		"resources": len(state.Resources),
	}
	data, err := marshalVersioned(result)
	if err != nil {
		return
	}
	fmt.Fprintln(w, string(data))
}
