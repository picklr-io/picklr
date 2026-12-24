package state

import (
	"fmt"
	"os"
	"strings"
	"sync"
)

var keyOverride struct {
	sync.Mutex
	set bool
	key string
}

// EncryptionKey returns the state encryption key: the one set with UseKey,
// else PICKLR_STATE_ENCRYPTION_KEY or the file PICKLR_STATE_ENCRYPTION_KEY_FILE
// names. It is "" when encryption is off.
func EncryptionKey() (string, error) {
	keyOverride.Lock()
	set, key := keyOverride.set, keyOverride.key
	keyOverride.Unlock()
	if set {
		return key, nil
	}
	return KeyFromEnv(EncryptionKeyEnvVar)
}

// UseKey makes EncryptionKey return key ("" for none), whatever the
// environment says, until the returned function is called.
func UseKey(key string) (restore func()) {
	keyOverride.Lock()
	prevSet, prev := keyOverride.set, keyOverride.key
	keyOverride.set, keyOverride.key = true, key
	keyOverride.Unlock()
	return func() {
		keyOverride.Lock()
		keyOverride.set, keyOverride.key = prevSet, prev
		keyOverride.Unlock()
	}
}

// KeyFromEnv reads a key from the environment variable name, or from the
// file that name_FILE points at, without its trailing newline. Setting both
// is an error, and so is a key file that is empty or can't be read.
func KeyFromEnv(name string) (string, error) {
	value := os.Getenv(name)
	file := os.Getenv(name + "_FILE")
	if file == "" {
		return value, nil
	}
	if value != "" {
		return "", fmt.Errorf("both %s and %s_FILE are set: use one", name, name)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return "", fmt.Errorf("failed to read %s_FILE: %w", name, err)
	}
	key := strings.TrimRight(string(data), "\r\n")
	if key == "" {
		return "", fmt.Errorf("%s_FILE %s is empty", name, file)
	}
	return key, nil
}

// keyHint names the ways to give the key, for errors.
func keyHint(name string) string {
	return fmt.Sprintf("%s (or %s_FILE)", name, name)
}

// KeyHint names the ways to give the state encryption key, for errors.
func KeyHint() string { return keyHint(EncryptionKeyEnvVar) }
