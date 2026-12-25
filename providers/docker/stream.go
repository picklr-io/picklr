package docker

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

// streamTailLines is how many lines of build output a failure includes.
const streamTailLines = 10

// streamMessage is one message of the JSON stream the daemon sends for an
// image build or pull.
type streamMessage struct {
	Stream      string `json:"stream"`
	Status      string `json:"status"`
	Error       string `json:"error"`
	ErrorDetail *struct {
		Message string `json:"message"`
	} `json:"errorDetail"`
}

// readStream reads a build or pull stream to its end and returns the error
// the daemon reported in it, if any, with the last lines of output before
// it, which the daemon reports only inside the stream.
func readStream(r io.Reader) error {
	dec := json.NewDecoder(r)
	var tail []string
	for {
		var msg streamMessage
		if err := dec.Decode(&msg); err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return fmt.Errorf("reading Docker output: %w", err)
		}
		reported := msg.Error
		if msg.ErrorDetail != nil && msg.ErrorDetail.Message != "" {
			reported = msg.ErrorDetail.Message
		}
		if reported != "" {
			if len(tail) == 0 {
				return errors.New(reported)
			}
			return fmt.Errorf("%s\n%s", reported, strings.Join(tail, "\n"))
		}
		for _, line := range strings.Split(strings.TrimRight(msg.Stream, "\n"), "\n") {
			if strings.TrimSpace(line) == "" {
				continue
			}
			tail = append(tail, "  "+line)
			if len(tail) > streamTailLines {
				tail = tail[1:]
			}
		}
	}
}
