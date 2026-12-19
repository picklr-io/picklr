package state

import (
	"fmt"
	"os"
	"strings"
)

// LockedError reports that another process holds the state lock.
type LockedError struct {
	ID      string // pass to `picklr force-unlock`
	Who     string
	Created string
}

func (e *LockedError) Error() string {
	var b strings.Builder
	b.WriteString("state is locked by another process")
	if e.Who != "" {
		fmt.Fprintf(&b, " (%s", e.Who)
		if e.Created != "" {
			fmt.Fprintf(&b, ", since %s", e.Created)
		}
		b.WriteString(")")
	}
	if e.ID != "" {
		fmt.Fprintf(&b, ". If no picklr command is running, release it with: picklr force-unlock %s", e.ID)
	}
	return b.String()
}

// lockOwner describes this process for lock records.
func lockOwner() string {
	host, _ := os.Hostname()
	user := os.Getenv("USER")
	if user == "" {
		user = os.Getenv("USERNAME")
	}
	if user != "" {
		host = user + "@" + host
	}
	return fmt.Sprintf("pid %d on %s", os.Getpid(), host)
}
