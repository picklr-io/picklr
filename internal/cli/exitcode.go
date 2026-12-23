package cli

import "fmt"

// ExitCodeError ends the command with an exit code other than 1 and no
// error message: `plan --detailed-exitcode` exits 2 when there are changes.
type ExitCodeError struct {
	Code int
}

func (e *ExitCodeError) Error() string {
	return fmt.Sprintf("exit status %d", e.Code)
}
