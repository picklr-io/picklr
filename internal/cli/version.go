package cli

import (
	"fmt"
	"runtime"
	"runtime/debug"

	"github.com/spf13/cobra"
)

// Version is set at build time via ldflags.
var Version = "dev"

// resolvedVersion prefers the ldflags value, then the module version recorded
// by `go install github.com/picklr-io/picklr/cmd/picklr@vX.Y.Z`.
func resolvedVersion() string {
	if Version != "dev" {
		return Version
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	return Version
}

var versionCmd = &cobra.Command{
	Use:   "version",
	Short: "Print the version number",
	Run: func(cmd *cobra.Command, args []string) {
		fmt.Printf("picklr version %s (%s/%s)\n", resolvedVersion(), runtime.GOOS, runtime.GOARCH)
	},
}
