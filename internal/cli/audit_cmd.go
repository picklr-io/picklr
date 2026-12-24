package cli

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

var auditCmd = &cobra.Command{
	Use:   "audit",
	Short: "Print the audit log of commands that changed state",
	Long: `Print the audit log: one entry per command that changed state, oldest
first, with its time, operation, workspace, user, the serial it wrote, its
change counts and its error if it failed.

Example:
  picklr audit --last 10
  picklr audit --operation apply --operation destroy --since 24h
  picklr audit --json`,
	Args: cobra.NoArgs,
	RunE: runAudit,
}

var (
	auditOperations []string
	auditSince      string
	auditLast       int
	auditJSON       bool
)

func init() {
	auditCmd.Flags().StringSliceVar(&auditOperations, "operation", nil, "Only entries for these operations (e.g. apply, destroy, state.rm; repeatable)")
	auditCmd.Flags().StringVar(&auditSince, "since", "", "Only entries at or after this time: a duration back from now (24h) or an RFC 3339 time")
	auditCmd.Flags().IntVar(&auditLast, "last", 0, "Only the last N matching entries")
	auditCmd.Flags().BoolVar(&auditJSON, "json", false, "Print the entries as a JSON array")
}

// parseSince turns --since into a time: a duration back from now, or an
// RFC 3339 time.
func parseSince(s string, now time.Time) (time.Time, error) {
	if d, err := time.ParseDuration(s); err == nil {
		return now.Add(-d), nil
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}
	return time.Time{}, fmt.Errorf("--since %q is neither a duration (24h) nor an RFC 3339 time", s)
}

// readAuditLog reads every entry in the audit log, or none when there
// isn't one.
func readAuditLog(path string) ([]AuditEntry, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to read audit log: %w", err)
	}
	defer f.Close()
	var entries []AuditEntry
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	for line := 1; sc.Scan(); line++ {
		if strings.TrimSpace(sc.Text()) == "" {
			continue
		}
		var e AuditEntry
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			return nil, fmt.Errorf("%s line %d: %w", path, line, err)
		}
		entries = append(entries, e)
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("failed to read audit log: %w", err)
	}
	return entries, nil
}

// filterAudit keeps the entries matching operations (any, when empty) at or
// after since (any, when zero), then the last n of them (all, when 0).
func filterAudit(entries []AuditEntry, operations []string, since time.Time, n int) []AuditEntry {
	out := []AuditEntry{}
	for _, e := range entries {
		if len(operations) > 0 && !containsString(operations, e.Operation) {
			continue
		}
		if !since.IsZero() {
			at, err := time.Parse(time.RFC3339, e.Timestamp)
			if err != nil || at.Before(since) {
				continue
			}
		}
		out = append(out, e)
	}
	if n > 0 && len(out) > n {
		out = out[len(out)-n:]
	}
	return out
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// formatAuditEntry is one line of picklr audit's output.
func formatAuditEntry(e AuditEntry) string {
	parts := []string{e.Timestamp, e.Operation, "workspace=" + e.Workspace, "user=" + e.User}
	if e.Serial > 0 {
		parts = append(parts, fmt.Sprintf("serial=%d", e.Serial))
	}
	var counts []string
	for _, k := range []string{"create", "update", "replace", "delete", "read"} {
		if n := e.Summary[k]; n > 0 {
			counts = append(counts, fmt.Sprintf("%s=%d", k, n))
		}
	}
	parts = append(parts, counts...)
	failed := 0
	for _, c := range e.Changes {
		if c.Failed {
			failed++
		}
	}
	if failed > 0 {
		parts = append(parts, fmt.Sprintf("failed=%d", failed))
	}
	line := strings.Join(parts, "  ")
	if e.Error != "" {
		line += "  error: " + e.Error
	}
	return line
}

func runAudit(cmd *cobra.Command, args []string) error {
	var since time.Time
	if auditSince != "" {
		t, err := parseSince(auditSince, time.Now())
		if err != nil {
			return err
		}
		since = t
	}
	if auditLast < 0 {
		return fmt.Errorf("--last must be 0 or more")
	}
	path := auditLogPath()
	if path == "" {
		return fmt.Errorf("the audit log is off (%s=off)", auditLogEnv)
	}
	entries, err := readAuditLog(path)
	if err != nil {
		return err
	}
	entries = filterAudit(entries, auditOperations, since, auditLast)
	if auditJSON {
		return printJSON(entries)
	}
	return printAudit(cliOutput(), entries)
}

func printAudit(w io.Writer, entries []AuditEntry) error {
	if len(entries) == 0 {
		fmt.Fprintln(w, "No audit entries.")
		return nil
	}
	for _, e := range entries {
		fmt.Fprintln(w, formatAuditEntry(e))
	}
	return nil
}
