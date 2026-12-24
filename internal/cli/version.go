package cli

import (
	"fmt"
	"runtime"
	"runtime/debug"

	"github.com/picklr-io/picklr/internal/provider"
	"github.com/spf13/cobra"
)

// Version is set at build time via ldflags.
var Version = "dev"

var versionJSON bool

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

// versionInfo is what `version --json` prints.
type versionInfo struct {
	Version   string   `json:"version"`
	Commit    string   `json:"commit,omitempty"`
	Modified  bool     `json:"modified,omitempty"`
	GoVersion string   `json:"go_version"`
	Platform  string   `json:"platform"`
	Providers []string `json:"providers"`
}

func currentVersionInfo() versionInfo {
	v := versionInfo{
		Version:   resolvedVersion(),
		GoVersion: runtime.Version(),
		Platform:  runtime.GOOS + "/" + runtime.GOARCH,
		Providers: provider.Builtin(),
	}
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, s := range info.Settings {
			switch s.Key {
			case "vcs.revision":
				v.Commit = s.Value
			case "vcs.modified":
				v.Modified = s.Value == "true"
			}
		}
	}
	return v
}

var versionCmd = &cobra.Command{
	Use:   "version",
	Short: "Print the version number",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		if versionJSON {
			return printJSON(currentVersionInfo())
		}
		fmt.Fprintf(cliOutput(), "picklr version %s (%s/%s)\n", resolvedVersion(), runtime.GOOS, runtime.GOARCH)
		return nil
	},
}

func init() {
	versionCmd.Flags().BoolVar(&versionJSON, "json", false, "Print the version, commit, Go version, platform and built-in providers as JSON")
}
