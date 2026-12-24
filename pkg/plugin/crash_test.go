package plugin

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestStderrTail(t *testing.T) {
	var tail stderrTail
	fmt.Fprint(&tail, `{"@level":"debug","@message":"plugin address"}`+"\n")
	for i := range 30 {
		fmt.Fprintf(&tail, "line %d\n", i)
	}
	fmt.Fprint(&tail, "partial")
	lines := tail.Lines()
	assert.Len(t, lines, stderrLinesKept)
	assert.Equal(t, "line 11", lines[0])
	assert.Equal(t, "partial", lines[len(lines)-1])
}

func TestExitedError(t *testing.T) {
	cause := errors.New("unavailable")
	err := &ExitedError{Path: "/p/picklr-provider-x", RPC: "Apply", Stderr: []string{"panic: boom"}, Err: cause}
	assert.ErrorIs(t, err, cause)
	assert.True(t, strings.HasPrefix(err.Error(), "provider plugin /p/picklr-provider-x exited unexpectedly during Apply"))
	assert.Contains(t, err.Error(), "\n    panic: boom")
	assert.Contains(t, (&ExitedError{Path: "p", RPC: "Plan"}).Error(), "wrote nothing")
}
