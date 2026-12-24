package cli

import (
	"fmt"
	"os"

	"github.com/picklr-io/picklr/internal/state"
)

// encodePlanFile returns a plan file's bytes: the versioned JSON plan,
// encrypted like state when PICKLR_STATE_ENCRYPTION_KEY is set, because a
// saved plan keeps the real values of sensitive properties for apply.
func encodePlanFile(plan any) ([]byte, error) {
	data, err := marshalVersioned(plan)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal plan: %w", err)
	}
	data, err = state.EncryptState(data)
	if err != nil {
		return nil, fmt.Errorf("failed to encrypt plan: %w", err)
	}
	return data, nil
}

// readPlanFile reads a file that may be a saved plan, decrypting it when
// it was written encrypted.
func readPlanFile(path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return decodePlanFile(path, data)
}

func decodePlanFile(path string, data []byte) ([]byte, error) {
	if !state.IsEncrypted(data) {
		return data, nil
	}
	key, err := state.EncryptionKey()
	if err != nil {
		return nil, err
	}
	if key == "" {
		return nil, fmt.Errorf("saved plan %s is encrypted: set %s to the key it was saved with", path, state.KeyHint())
	}
	plain, err := state.DecryptState(data)
	if err != nil {
		return nil, fmt.Errorf("saved plan %s: %w", path, err)
	}
	return plain, nil
}
