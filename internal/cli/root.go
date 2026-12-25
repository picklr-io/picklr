package cli

import (
	"fmt"
	"github.com/picklr-io/picklr/internal/provider"
	"github.com/picklr-io/picklr/pkg/plugin"
	"os"
	"strings"

	"github.com/picklr-io/picklr/internal/eval"
	"github.com/picklr-io/picklr/internal/logging"
	"github.com/spf13/cobra"
)

var (
	noColor  bool
	targets  []string
	replace  []string
	logLevel string
	logFile  string
	chdir    string
)

var rootCmd = &cobra.Command{
	Use:   "picklr",
	Short: "PKL-native Infrastructure as Code",
	Long: `Picklr is a type-safe infrastructure as code tool built on Apple's PKL language.

It provides a clean, deterministic way to manage cloud infrastructure with:
  - Type-safe resource definitions
  - Git-native state management
  - Human-readable plans and state files
  - Unified language for config, plans, and state`,
	// Errors are printed once by main; usage is only useful for flag/arg mistakes,
	// which cobra reports before RunE runs.
	SilenceErrors: true,
	PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
		cmd.SilenceUsage = true
		auditOperation = strings.ReplaceAll(strings.TrimPrefix(cmd.CommandPath(), cmd.Root().Name()+" "), " ", ".")
		// --chdir comes first: everything after it, prop files included,
		// resolves relative paths in the new directory.
		if chdir != "" {
			if err := os.Chdir(chdir); err != nil {
				return fmt.Errorf("--chdir: %w", err)
			}
		}
		level, file := logSettings(cmd, os.Getenv)
		if err := logging.Configure(level, file); err != nil {
			return fmt.Errorf("--log-level/--log-file: %w", err)
		}
		noColor = resolveColor(os.Getenv, isTerminal(os.Stdout))
		if err := checkLockFlags(); err != nil {
			return err
		}
		if err := checkWorkspaceEnv(); err != nil {
			return err
		}
		n, err := resolveBackups(cmd.Flags().Changed("backups"), os.Getenv)
		if err != nil {
			return err
		}
		keptBackups = n
		if lockTimeout, err = resolveLockTimeout(cmd.Flags().Changed("lock-timeout"), lockTimeout, os.Getenv); err != nil {
			return err
		}
		return loadExternalProps()
	},
}

// Execute runs the root command
// logSettings resolves the log level and file: the flags, else the
// PICKLR_LOG_LEVEL and PICKLR_LOG_FILE environment variables.
func logSettings(cmd *cobra.Command, getenv func(string) string) (level, file string) {
	level, file = logLevel, logFile
	if !cmd.Flags().Changed("log-level") {
		if v := getenv("PICKLR_LOG_LEVEL"); v != "" {
			level = v
		}
	}
	if !cmd.Flags().Changed("log-file") {
		if v := getenv("PICKLR_LOG_FILE"); v != "" {
			file = v
		}
	}
	return level, file
}

func Execute() error {
	ctx, release := interruptContext()
	err := rootCmd.ExecuteContext(ctx)
	release()
	// Stop provider plugins before anything else, so none outlives the
	// command.
	plugin.CleanupClients()
	finishAudit(err)
	_ = logging.Close()
	return err
}

func init() {
	eval.PicklrVersion = resolvedVersion()
	eval.PluginSchema = provider.PluginSchema
	provider.Required = requiredByConfig
	rootCmd.PersistentFlags().StringVar(&chdir, "chdir", "", "Switch to this directory before running the command; main.pkl, .picklr and every relative path are found there")
	rootCmd.PersistentFlags().BoolVar(&noColor, "no-color", false, "Disable color output (also NO_COLOR; color is on only when output is a terminal, or with FORCE_COLOR)")
	rootCmd.PersistentFlags().StringSliceVar(&targets, "target", nil, "Restrict operations to specific resources (can be specified multiple times)")
	rootCmd.PersistentFlags().StringToStringVarP(&propFlags, "prop", "D", nil, "Set an external property read with read(\"prop:<key>\") (format: key=value; repeatable)")
	rootCmd.PersistentFlags().StringArrayVar(&propFiles, "prop-file", nil, "Read external properties from a file of key=value lines or a JSON object (repeatable; -D wins)")
	rootCmd.PersistentFlags().StringVar(&logLevel, "log-level", "info", "Set log level: debug, info, warn or error (also PICKLR_LOG_LEVEL)")
	rootCmd.PersistentFlags().StringVar(&logFile, "log-file", "", "Append logs to this file as JSON lines instead of writing them to stderr (also PICKLR_LOG_FILE)")
	rootCmd.PersistentFlags().StringVar(&backupsFlag, "backups", "", "How many backups of each workspace's state to keep, or \"off\" (default 10; also PICKLR_STATE_BACKUPS)")
	rootCmd.PersistentFlags().BoolVar(&lockEnabled, "lock", true, "Lock the state while changing it; --lock=false skips the lock (only when nothing else can change the state)")
	rootCmd.PersistentFlags().DurationVar(&lockTimeout, "lock-timeout", 0, "How long to wait for the state lock when another process holds it (e.g. 2m; also PICKLR_LOCK_TIMEOUT)")

	rootCmd.AddCommand(initCmd)
	rootCmd.AddCommand(validateCmd)
	rootCmd.AddCommand(providersCmd)
	rootCmd.AddCommand(planCmd)
	rootCmd.AddCommand(applyCmd)
	rootCmd.AddCommand(destroyCmd)
	rootCmd.AddCommand(stateCmd)
	rootCmd.AddCommand(forceUnlockCmd)
	rootCmd.AddCommand(importCmd)
	rootCmd.AddCommand(auditCmd)
	rootCmd.AddCommand(outputCmd)
	rootCmd.AddCommand(checkCmd)
	rootCmd.AddCommand(testCmd)
	rootCmd.AddCommand(showCmd)
	rootCmd.AddCommand(refreshCmd)
	rootCmd.AddCommand(graphCmd)
	rootCmd.AddCommand(taintCmd)
	rootCmd.AddCommand(untaintCmd)
	rootCmd.AddCommand(workspaceCmd)
	rootCmd.AddCommand(fmtCmd)
	rootCmd.AddCommand(consoleCmd)
	rootCmd.AddCommand(policyCmd)
	rootCmd.AddCommand(migrateCmd)
	rootCmd.AddCommand(versionCmd)
}
