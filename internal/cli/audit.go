package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"time"

	"github.com/picklr-io/picklr/internal/engine"
	"github.com/picklr-io/picklr/internal/ir"
	"github.com/picklr-io/picklr/internal/logging"
	"github.com/picklr-io/picklr/internal/state"
)

// AuditEntry represents a single audit log entry.
type AuditEntry struct {
	Timestamp string         `json:"timestamp"`
	Operation string         `json:"operation"` // the command: "apply", "destroy", "import", "state.rm", "taint", ...
	User      string         `json:"user"`
	Workspace string         `json:"workspace"`
	Serial    int            `json:"serial,omitempty"` // of the last state the command wrote
	Changes   []AuditChange  `json:"changes,omitempty"`
	Summary   map[string]int `json:"summary,omitempty"`
	Error     string         `json:"error,omitempty"`
}

// AuditChange records a single resource change an apply or destroy carried
// out, or failed to.
type AuditChange struct {
	Address string `json:"address"`
	Action  string `json:"action"`
	Failed  bool   `json:"failed,omitempty"`
}

// auditOperation names the running command for its audit entry ("state.rm"),
// set in root's PersistentPreRunE. pendingAudit is that entry, begun when
// the command first changes state (or calls noteAudit), and written by
// Execute once the command returns, with its error if it failed.
var (
	auditOperation string
	pendingAudit   *AuditEntry
)

// noteAudit returns the running command's audit entry, starting it.
func noteAudit() *AuditEntry {
	if pendingAudit == nil {
		pendingAudit = &AuditEntry{Operation: auditOperation}
	}
	return pendingAudit
}

// finishAudit writes the pending audit entry, if the command changed state.
func finishAudit(err error) {
	entry := pendingAudit
	pendingAudit = nil
	if entry == nil || entry.Operation == "" {
		return
	}
	if err != nil {
		entry.Error = err.Error()
	}
	_ = writeAuditLog(*entry)
}

// auditedBackend records each state write in the running command's audit
// entry. openState wraps every backend in it, so no write goes unlogged.
type auditedBackend struct {
	state.Backend
}

func (b auditedBackend) Unwrap() state.Backend { return b.Backend }

func (b auditedBackend) Write(ctx context.Context, st *ir.State) error {
	if err := b.Backend.Write(ctx, st); err != nil {
		logging.Logger().Debug("state write failed", "serial", st.Serial, "error", err)
		return err
	}
	logging.Logger().Debug("state written", "serial", st.Serial, "resources", len(st.Resources), "workspace", currentWorkspace())
	noteAudit().Serial = st.Serial
	return nil
}

func (b auditedBackend) Read(ctx context.Context) (*ir.State, error) {
	st, err := b.Backend.Read(ctx)
	if err != nil {
		logging.Logger().Debug("state read failed", "error", err)
		return nil, err
	}
	logging.Logger().Debug("state read", "serial", st.Serial, "resources", len(st.Resources), "workspace", currentWorkspace())
	return st, nil
}

// auditCallback records each resource an apply or destroy completes or
// fails in the audit entry, then calls cb.
func auditCallback(plan *ir.Plan, cb engine.ApplyCallback) engine.ApplyCallback {
	entry := noteAudit()
	entry.Summary = map[string]int{
		"create":  plan.Summary.Create,
		"update":  plan.Summary.Update,
		"delete":  plan.Summary.Delete,
		"replace": plan.Summary.Replace,
		"read":    plan.Summary.Read,
	}
	return func(event engine.ApplyEvent) {
		switch event.Status {
		case "completed":
			entry.Changes = append(entry.Changes, AuditChange{Address: event.Address, Action: event.Action})
		case "failed":
			entry.Changes = append(entry.Changes, AuditChange{Address: event.Address, Action: event.Action, Failed: true})
		}
		if cb != nil {
			cb(event)
		}
	}
}

// auditLogPath returns the path to the audit log file.
// auditLogEnv names the environment variable that moves the audit log, or
// turns it off with "off".
const auditLogEnv = "PICKLR_AUDIT_LOG"

// auditLogPath is where the audit log is written and read: PICKLR_AUDIT_LOG,
// or .picklr/audit.log. It is "" when the variable is "off".
func auditLogPath() string {
	switch v := os.Getenv(auditLogEnv); {
	case strings.EqualFold(v, "off"):
		return ""
	case v != "":
		return v
	}
	return filepath.Join(picklrDir(), "audit.log")
}

// writeAuditLog appends an audit entry to the audit log file.
func writeAuditLog(entry AuditEntry) error {
	if entry.Timestamp == "" {
		entry.Timestamp = time.Now().UTC().Format(time.RFC3339)
	}
	if entry.User == "" {
		entry.User = currentUser()
	}
	if entry.Workspace == "" {
		entry.Workspace = currentWorkspace()
	}

	data, err := json.Marshal(entry)
	if err != nil {
		return fmt.Errorf("failed to marshal audit entry: %w", err)
	}

	path := auditLogPath()
	if path == "" {
		return nil
	}
	if err := appendAuditLine(path, data); err != nil {
		// The command already ran: say the log missed it, don't fail.
		fmt.Fprintf(os.Stderr, "Warning: couldn't write the audit log %s: %v\n", path, err)
		return err
	}
	return nil
}

func appendAuditLine(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, state.PrivateFileMode)
	if err != nil {
		return err
	}
	// A log created before it was kept private keeps its mode on open.
	_ = f.Chmod(state.PrivateFileMode)
	if _, err := f.Write(append(data, '\n')); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func currentUser() string {
	if user := os.Getenv("USER"); user != "" {
		return user
	}
	if user := os.Getenv("USERNAME"); user != "" {
		return user
	}
	// Containers and some CI runners set neither: ask the OS.
	if u, err := user.Current(); err == nil && u.Username != "" {
		return u.Username
	}
	return "unknown"
}
