package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/picklr-io/picklr/internal/eval"
	"github.com/picklr-io/picklr/internal/ir"
	"github.com/picklr-io/picklr/internal/logging"
	"github.com/picklr-io/picklr/internal/state"
)

// defaultStateBackups is how many backups of each workspace's state are kept.
const defaultStateBackups = 10

// backupsFlag is --backups as given; keptBackups is what root's
// PersistentPreRunE resolved from it and PICKLR_STATE_BACKUPS.
var (
	backupsFlag string
	keptBackups = defaultStateBackups
)

// stateBackupsKept returns how many state backups to keep.
func stateBackupsKept() int {
	return keptBackups
}

// resolveBackups returns how many backups to keep: --backups, else
// PICKLR_STATE_BACKUPS, else defaultStateBackups. Each is a count or "off"
// (none).
func resolveBackups(flagSet bool, getenv func(string) string) (int, error) {
	v, source := backupsFlag, "--backups"
	if !flagSet {
		v, source = getenv("PICKLR_STATE_BACKUPS"), "PICKLR_STATE_BACKUPS"
	}
	if v == "" {
		return defaultStateBackups, nil
	}
	if strings.EqualFold(v, "off") {
		return 0, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("%s must be a number of backups to keep or \"off\", not %q", source, v)
	}
	return n, nil
}

// backupDir is where the backups of a workspace's state are kept.
func backupDir(wd, workspace string) string {
	return filepath.Join(wd, picklrDir(), "backups", workspace)
}

// backupFile names the backup of the state with the given serial.
func backupFile(dir string, serial int) string {
	return filepath.Join(dir, fmt.Sprintf("state-%d.pkl", serial))
}

// backupSerial returns the serial a backup file name records.
func backupSerial(name string) (int, bool) {
	if !strings.HasPrefix(name, "state-") || !strings.HasSuffix(name, ".pkl") {
		return 0, false
	}
	n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(name, "state-"), ".pkl"))
	return n, err == nil
}

// backupSerials lists the serials of the backups in dir, oldest first.
func backupSerials(dir string) ([]int, error) {
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to list state backups: %w", err)
	}
	var serials []int
	for _, e := range entries {
		if n, ok := backupSerial(e.Name()); ok && !e.IsDir() {
			serials = append(serials, n)
		}
	}
	sort.Ints(serials)
	return serials, nil
}

// backedUp records the backup directories this process has already backed
// up, so a command that writes state several times (apply writes as it
// goes) keeps only the state it started from.
var backedUp = struct {
	sync.Mutex
	dirs map[string]bool
}{dirs: map[string]bool{}}

// backedUpBackend keeps a copy of the state a command replaces: before the
// command's first write, the state being replaced is written to the
// workspace's backup directory (encrypted like local state when
// PICKLR_STATE_ENCRYPTION_KEY is set), and the oldest backups beyond
// stateBackupsKept are removed. openState wraps every backend in it.
type backedUpBackend struct {
	state.Backend
	dir       string
	evaluator *eval.Evaluator
}

func (b backedUpBackend) Unwrap() state.Backend { return b.Backend }

func (b backedUpBackend) Write(ctx context.Context, st *ir.State) error {
	b.backup(ctx)
	return b.Backend.Write(ctx, st)
}

// backup saves the current state before the first write. A failure is a
// warning: losing the backup must not lose the write.
func (b backedUpBackend) backup(ctx context.Context) {
	keep := stateBackupsKept()
	if keep <= 0 {
		return
	}
	backedUp.Lock()
	done := backedUp.dirs[b.dir]
	backedUp.dirs[b.dir] = true
	backedUp.Unlock()
	if done {
		return
	}
	current, err := b.Backend.Read(ctx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Warning: could not read state to back it up: %v\n", err)
		return
	}
	if current.Serial == 0 && len(current.Resources) == 0 && len(current.Data) == 0 && len(current.Outputs) == 0 {
		return
	}
	path := backupFile(b.dir, current.Serial)
	if err := state.NewManager(path, b.evaluator).Write(ctx, current); err != nil {
		fmt.Fprintf(os.Stderr, "Warning: could not back up state: %v\n", err)
		return
	}
	logging.Logger().Debug("state backed up", "serial", current.Serial, "path", path)
	pruneBackups(b.dir, keep)
}

// pruneBackups removes all but the newest keep backups in dir.
func pruneBackups(dir string, keep int) {
	serials, err := backupSerials(dir)
	if err != nil {
		return
	}
	for len(serials) > keep {
		_ = os.Remove(backupFile(dir, serials[0]))
		serials = serials[1:]
	}
}
