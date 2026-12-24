package plugin

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var (
	appVersionMismatch  = regexp.MustCompile(`incompatible API version with plugin\. Plugin version: (\d+)`)
	coreVersionMismatch = regexp.MustCompile(`incompatible core API version with plugin\. Plugin version: (\d+)`)
	unrecognizedMessage = regexp.MustCompile(`Unrecognized remote plugin message: ([^\n]*)`)
)

// startError explains why the plugin at path failed to start, replacing
// go-plugin's general advice with what applies to Picklr plugins.
func startError(path string, err error, exited bool, stderr []string) error {
	msg := err.Error()
	switch {
	case appVersionMismatch.MatchString(msg):
		v, _ := strconv.Atoi(appVersionMismatch.FindStringSubmatch(msg)[1])
		return fmt.Errorf("provider plugin %s speaks Picklr plugin protocol %d, but this Picklr speaks %d: "+
			"rebuild the plugin against a github.com/picklr-io/picklr/pkg/plugin that speaks %d, or use a Picklr release that speaks %d",
			path, v, Handshake.ProtocolVersion, Handshake.ProtocolVersion, v)
	case coreVersionMismatch.MatchString(msg):
		v := coreVersionMismatch.FindStringSubmatch(msg)[1]
		return fmt.Errorf("provider plugin %s was built with an incompatible hashicorp/go-plugin (core protocol %s): rebuild it against the go-plugin version Picklr uses", path, v)
	case unrecognizedMessage.MatchString(msg) && strings.TrimSpace(unrecognizedMessage.FindStringSubmatch(msg)[1]) != "":
		got := strings.TrimSpace(unrecognizedMessage.FindStringSubmatch(msg)[1])
		return fmt.Errorf("%s is not a Picklr provider plugin: it printed %q where the plugin handshake belongs "+
			"(plugins call plugin.Serve from github.com/picklr-io/picklr/pkg/plugin, and must not write to stdout before it)", path, got)
	case exited:
		return withStderr(fmt.Sprintf("provider plugin %s exited before it started", path), stderr)
	}
	return fmt.Errorf("starting provider plugin %s: %w", path, err)
}

func withStderr(head string, stderr []string) error {
	if len(stderr) == 0 {
		return fmt.Errorf("%s (it wrote nothing to stderr)", head)
	}
	return fmt.Errorf("%s; the last lines it wrote to stderr:\n    %s", head, strings.Join(stderr, "\n    "))
}
