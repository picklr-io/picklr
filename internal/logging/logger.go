package logging

import (
	"fmt"
	"log/slog"
	"os"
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
// for a level it doesn't know.
func Configure(level string) error {
	lvl, err := ParseLevel(level)
	if err != nil {
		return err
	}
	setLevel(lvl)
	return nil
}

func setLevel(lvl slog.Level) {

	handler := slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{
		Level: lvl,
	})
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
