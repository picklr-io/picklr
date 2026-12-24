package eval

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// PicklrVersion is the running Picklr's version, checked against a
// configuration's requiredVersion. The CLI sets it; development builds,
// whose version isn't x.y.z, skip the check.
var PicklrVersion string

// ErrUnsupportedVersion is wrapped by the error a configuration's
// requiredVersion gives when this Picklr is outside it.
var ErrUnsupportedVersion = errors.New("unsupported Picklr version")

// CheckRequiredVersion reports whether version satisfies constraint: a
// comma-separated list of conditions, each an operator (=, !=, >, >=, <,
// <=, or ~> for "this version or a later patch/minor") and a version, all
// of which must hold. An empty constraint or a development build (a version
// that isn't x.y.z, or a Go pseudo-version) passes.
func CheckRequiredVersion(constraint, version string) error {
	constraint = strings.TrimSpace(constraint)
	if constraint == "" {
		return nil
	}
	have, ok := parseVersion(version)
	if !ok || pseudoVersion.MatchString(version) {
		return nil
	}
	for _, part := range strings.Split(constraint, ",") {
		part = strings.TrimSpace(part)
		op := "="
		for _, o := range []string{">=", "<=", "!=", "~>", ">", "<", "="} {
			if strings.HasPrefix(part, o) {
				op, part = o, strings.TrimSpace(part[len(o):])
				break
			}
		}
		want, ok := parseVersion(part)
		if !ok {
			return fmt.Errorf("requiredVersion %q: %q is not a version like 1.2.3", constraint, part)
		}
		c := compareVersions(have, want)
		var met bool
		switch op {
		case "=":
			met = c == 0
		case "!=":
			met = c != 0
		case ">":
			met = c > 0
		case ">=":
			met = c >= 0
		case "<":
			met = c < 0
		case "<=":
			met = c <= 0
		case "~>":
			// ~> 1.2 allows 1.x from 1.2; ~> 1.2.3 allows 1.2.x from 1.2.3.
			upper := want
			if strings.Count(part, ".") >= 2 {
				upper = [3]int{want[0], want[1] + 1, 0}
			} else {
				upper = [3]int{want[0] + 1, 0, 0}
			}
			met = c >= 0 && compareVersions(have, upper) < 0
		}
		if !met {
			return fmt.Errorf("%w: this configuration requires Picklr %s, but this is Picklr %s", ErrUnsupportedVersion, constraint, strings.TrimPrefix(version, "v"))
		}
	}
	return nil
}

// pseudoVersion matches the versions Go records for untagged builds
// (v0.17.1-0.20261224091603-ae040b09f8cc), which are development builds too.
var pseudoVersion = regexp.MustCompile(`-(\d+\.)*\d{14}-[0-9a-f]{12}`)

// parseVersion reads "1.2.3" or "v1.2" (missing parts are 0), ignoring
// any pre-release or build suffix.
func parseVersion(s string) ([3]int, bool) {
	var v [3]int
	s = strings.TrimPrefix(strings.TrimSpace(s), "v")
	if i := strings.IndexAny(s, "-+"); i >= 0 {
		s = s[:i]
	}
	parts := strings.Split(s, ".")
	if s == "" || len(parts) > 3 {
		return v, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return v, false
		}
		v[i] = n
	}
	return v, true
}

func compareVersions(a, b [3]int) int {
	for i := range a {
		if a[i] != b[i] {
			if a[i] < b[i] {
				return -1
			}
			return 1
		}
	}
	return 0
}
