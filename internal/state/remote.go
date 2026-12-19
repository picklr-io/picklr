package state

import (
	"context"
	"fmt"
	"os"

	"github.com/picklr-io/picklr/internal/eval"
	"github.com/picklr-io/picklr/internal/ir"
)

// loadStateBytes parses state fetched from a remote backend, decrypting it
// first when it is encrypted.
func loadStateBytes(ctx context.Context, evaluator *eval.Evaluator, content []byte) (*ir.State, error) {
	if IsEncrypted(content) {
		decrypted, err := DecryptState(content)
		if err != nil {
			return nil, fmt.Errorf("failed to decrypt remote state: %w", err)
		}
		content = decrypted
	}

	// The PKL evaluator reads modules from files.
	tmpFile, err := os.CreateTemp("", "picklr-state-*.pkl")
	if err != nil {
		return nil, fmt.Errorf("failed to create temp file: %w", err)
	}
	defer os.Remove(tmpFile.Name())

	if _, err := tmpFile.Write(content); err != nil {
		tmpFile.Close()
		return nil, fmt.Errorf("failed to write temp state file: %w", err)
	}
	tmpFile.Close()

	state, err := evaluator.LoadState(ctx, tmpFile.Name())
	if err != nil {
		return nil, fmt.Errorf("failed to parse remote state: %w", err)
	}
	return state, nil
}

// encodeState serializes state for a remote backend, encrypting it when
// PICKLR_STATE_ENCRYPTION_KEY is set.
func encodeState(state *ir.State) ([]byte, error) {
	if state.Lineage == "" {
		state.Lineage = NewLineage()
	}
	data, err := EncryptState([]byte(SerializeState(state)))
	if err != nil {
		return nil, fmt.Errorf("failed to encrypt state: %w", err)
	}
	return data, nil
}
