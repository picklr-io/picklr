package ir

import (
	"fmt"
	"path"
	"strings"
)

// ParseAddress splits a resource address (<type>.<name>) into its type and
// name. Provider-namespaced types contain a dot of their own
// (aws:S3.Bucket.logs is type aws:S3.Bucket, name logs), so the name starts
// after the first dot that follows the service.
func ParseAddress(addr string) (typ, name string, err error) {
	start := 0
	if colon := strings.Index(addr, ":"); colon >= 0 {
		dot := strings.Index(addr[colon:], ".")
		if dot < 0 {
			return "", "", fmt.Errorf("invalid resource address %q, expected <provider>:<Service>.<Resource>.<name>", addr)
		}
		start = colon + dot + 1
	}
	dot := strings.Index(addr[start:], ".")
	if dot < 0 {
		return "", "", fmt.Errorf("invalid resource address %q, expected <type>.<name>", addr)
	}
	typ, name = addr[:start+dot], addr[start+dot+1:]
	if typ == "" || name == "" {
		return "", "", fmt.Errorf("invalid resource address %q, expected <type>.<name>", addr)
	}
	return typ, name, nil
}

// Address is a resource's address, <type>.<name>.
func (r *ResourceState) Address() string {
	return r.Type + "." + r.Name
}

// IsAddressPattern reports whether p is a glob pattern (it holds *, ? or [)
// rather than an address or a type.
func IsAddressPattern(p string) bool {
	return strings.ContainsAny(p, "*?[")
}

// MatchAddress reports whether the resource with type typ and name name is
// selected by p: its exact address, its type (aws:S3.Bucket selects every
// bucket), or a glob pattern matched against the address or the type
// (null_resource.web-*, aws:EC2.*). A malformed pattern matches nothing.
func MatchAddress(p, typ, name string) bool {
	addr := typ + "." + name
	if p == addr || p == typ {
		return true
	}
	if !IsAddressPattern(p) {
		return false
	}
	if ok, _ := path.Match(p, addr); ok {
		return true
	}
	ok, _ := path.Match(p, typ)
	return ok
}
