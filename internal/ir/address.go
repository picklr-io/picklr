package ir

import (
	"fmt"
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
