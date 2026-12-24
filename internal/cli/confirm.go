package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

// confirmInput is where approval answers are read from (stdin outside
// tests).
var confirmInput io.Reader = os.Stdin

// errNoAnswer is returned when there is nothing to read an answer from.
var errNoAnswer = errors.New("no answer to the approval prompt (standard input is closed): run with --auto-approve to proceed without asking")

// confirm prints the question and reads one line. It returns nil for "y" or
// "yes", an error naming cancelled for any other answer, so the command
// exits non-zero, and errNoAnswer when input ends before a line is read.
func confirm(question, cancelled string) error {
	fmt.Print(question)
	line, err := bufio.NewReader(confirmInput).ReadString('\n')
	if err != nil && (line == "" || !errors.Is(err, io.EOF)) {
		fmt.Println()
		if errors.Is(err, io.EOF) {
			return errNoAnswer
		}
		return fmt.Errorf("reading the answer: %w", err)
	}
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return nil
	}
	return errors.New(cancelled)
}

// requireApprovalFlag refuses --json without --auto-approve: JSON output
// can't carry a prompt, and skipping it would change infrastructure
// unasked.
func requireApprovalFlag(command string, jsonOut, autoApprove bool) error {
	if jsonOut && !autoApprove {
		return fmt.Errorf("%s --json needs --auto-approve: JSON output can't ask for approval", command)
	}
	return nil
}
