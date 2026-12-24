package plugin

import (
	"io"

	"github.com/hashicorp/go-hclog"
)

// pluginLogger writes go-plugin's own messages, and what a plugin writes to
// stderr, to out at debug level; with no out they are dropped.
func pluginLogger(out io.Writer) hclog.Logger {
	if out == nil {
		return hclog.New(&hclog.LoggerOptions{Name: "plugin", Output: io.Discard, Level: hclog.Off})
	}
	return hclog.New(&hclog.LoggerOptions{Name: "plugin", Output: out, Level: hclog.Debug})
}
