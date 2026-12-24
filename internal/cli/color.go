package cli

import "os"

// resolveColor decides once, before any command runs, whether output is
// colored. --no-color and a non-empty NO_COLOR (https://no-color.org) turn
// it off; otherwise it is on only when stdout is a terminal, unless
// FORCE_COLOR is set (for CI logs that render ANSI colors).
func resolveColor(getenv func(string) string, stdoutIsTerminal bool) bool {
	if noColor || getenv("NO_COLOR") != "" {
		return true
	}
	if getenv("FORCE_COLOR") != "" {
		return false
	}
	return !stdoutIsTerminal
}

// isTerminal reports whether f is a character device (a terminal).
func isTerminal(f *os.File) bool {
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}
