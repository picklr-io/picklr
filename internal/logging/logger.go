package logging

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
)

var (
	logger   *slog.Logger
	curLevel slog.Level
)

// ParseLevel parses a log level name: debug, info, warn (warning) or
// error.
func ParseLevel(level string) (slog.Level, error) {
	switch strings.ToLower(level) {
	case "debug":
		return slog.LevelDebug, nil
	case "info", "":
		return slog.LevelInfo, nil
	case "warn", "warning":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	}
	return 0, fmt.Errorf("unknown log level %q (use debug, info, warn or error)", level)
}

// Init initializes the global structured logger. An unknown level means
// info; Configure reports it instead.
func Init(level string) {
	lvl, err := ParseLevel(level)
	if err != nil {
		lvl = slog.LevelInfo
	}
	setLevel(lvl)
}

// Configure sets up the logger at the named level, or returns an error
// for a level it doesn't know. Logs go to stderr as text, or, when file is
// set, appended to that file as JSON lines.
func Configure(level, file string) error {
	lvl, err := ParseLevel(level)
	if err != nil {
		return err
	}
	if file == "" {
		setOutput(lvl, nil)
		return nil
	}
	if dir := filepath.Dir(file); dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("log file: %w", err)
		}
	}
	f, err := os.OpenFile(file, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("log file: %w", err)
	}
	setOutput(lvl, f)
	return nil
}

// Close closes the log file Configure opened, if any; later logs go to
// stderr.
func Close() error {
	if logFile == nil {
		return nil
	}
	f := logFile
	logFile = nil // so setOutput doesn't close it too
	setOutput(curLevel, nil)
	return f.Close()
}

// logFile is the file logs are written to, or nil for stderr.
var logFile *os.File

func setLevel(lvl slog.Level) {
	setOutput(lvl, nil)
}

func setOutput(lvl slog.Level, f *os.File) {
	if logFile != nil && logFile != f {
		logFile.Close()
	}
	logFile = f
	opts := &slog.HandlerOptions{Level: lvl}
	var handler slog.Handler = slog.NewTextHandler(os.Stderr, opts)
	if f != nil {
		handler = slog.NewJSONHandler(f, opts)
	}
	logger = slog.New(handler)
	curLevel = lvl
	slog.SetDefault(logger)
	// Messages written through the standard "log" package come from libraries
	// (for example pkl-go's decoder warnings); only surface them in debug mode.
	slog.SetLogLoggerLevel(slog.LevelDebug)
}

// IsDebug reports whether debug logging is enabled.
func IsDebug() bool {
	Logger()
	return curLevel <= slog.LevelDebug
}

// Logger returns the global logger instance.
func Logger() *slog.Logger {
	if logger == nil {
		Init("info")
	}
	return logger
}

// Debug logs a debug message.
func Debug(msg string, args ...any) {
	Logger().Debug(msg, args...)
}

// Info logs an info message.
func Info(msg string, args ...any) {
	Logger().Info(msg, args...)
}

// Warn logs a warning message.
func Warn(msg string, args ...any) {
	Logger().Warn(msg, args...)
}

// Error logs an error message.
func Error(msg string, args ...any) {
	Logger().Error(msg, args...)
}
