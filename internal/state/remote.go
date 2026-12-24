package state

import (
	"context"
	"fmt"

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

	// Evaluated from memory, so decrypted state never reaches the disk.
	state, err := evaluator.LoadStateText(ctx, string(content))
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
