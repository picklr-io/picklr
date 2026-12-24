package state

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"strings"
	"sync"
)

const (
	// EncryptionKeyEnvVar is the environment variable for the state encryption key.
	EncryptionKeyEnvVar = "PICKLR_STATE_ENCRYPTION_KEY"

	// encryptedPrefix starts every encrypted file, in either format.
	encryptedPrefix = "# PICKLR_ENCRYPTED_STATE"

	// encryptedHeaderV1 marks the first format: the passphrase, zero-padded
	// or truncated to 32 bytes, is the AES key. It is still read.
	encryptedHeaderV1 = encryptedPrefix + "\n"

	// encryptedHeaderV2 marks the current format: base64 of a 16-byte salt,
	// the GCM nonce and the ciphertext, with the AES key derived from the
	// passphrase and salt by PBKDF2-SHA256.
	encryptedHeaderV2 = encryptedPrefix + " v2\n"

	saltSize = 16
	keySize  = 32
)

// kdfIterations is the PBKDF2-SHA256 iteration count (OWASP's 2023
// recommendation). Every v2 file is written with it.
const kdfIterations = 600_000

// v2AAD binds the ciphertext to the format, so a v2 body can't be passed
// off as anything else.
var v2AAD = []byte(encryptedHeaderV2)

var (
	keyCacheMu sync.Mutex
	// keyCache holds keys derived in this process, by passphrase and salt:
	// PBKDF2 is slow on purpose, and one command reads and writes several
	// files with the same key.
	keyCache = map[string][]byte{}
	// writeSalts holds the salt this process writes with, per passphrase.
	writeSalts = map[string][]byte{}
)

func deriveKey(passphrase string, salt []byte) ([]byte, error) {
	cacheKey := passphrase + "\x00" + string(salt)
	keyCacheMu.Lock()
	defer keyCacheMu.Unlock()
	if key, ok := keyCache[cacheKey]; ok {
		return key, nil
	}
	key, err := pbkdf2.Key(sha256.New, passphrase, salt, kdfIterations, keySize)
	if err != nil {
		return nil, fmt.Errorf("failed to derive key: %w", err)
	}
	keyCache[cacheKey] = key
	return key, nil
}

func writeSalt(passphrase string) ([]byte, error) {
	keyCacheMu.Lock()
	defer keyCacheMu.Unlock()
	if salt, ok := writeSalts[passphrase]; ok {
		return salt, nil
	}
	salt := make([]byte, saltSize)
	if _, err := rand.Read(salt); err != nil {
		return nil, fmt.Errorf("failed to generate salt: %w", err)
	}
	writeSalts[passphrase] = salt
	return salt, nil
}

func newGCM(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("failed to create cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("failed to create GCM: %w", err)
	}
	return gcm, nil
}

// EncryptState encrypts state content with the key EncryptionKey returns.
// Returns the content unchanged if no key is configured.
func EncryptState(content []byte) ([]byte, error) {
	passphrase, err := EncryptionKey()
	if err != nil {
		return nil, err
	}
	if passphrase == "" {
		return content, nil
	}
	return EncryptWith(content, passphrase)
}

// EncryptWith encrypts content in the v2 format: AES-256-GCM with a key
// derived from passphrase by PBKDF2-SHA256 and a random salt.
func EncryptWith(content []byte, passphrase string) ([]byte, error) {
	salt, err := writeSalt(passphrase)
	if err != nil {
		return nil, err
	}
	key, err := deriveKey(passphrase, salt)
	if err != nil {
		return nil, err
	}
	gcm, err := newGCM(key)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("failed to generate nonce: %w", err)
	}
	body := append(append([]byte{}, salt...), nonce...)
	body = gcm.Seal(body, nonce, content, v2AAD)
	return []byte(encryptedHeaderV2 + base64.StdEncoding.EncodeToString(body) + "\n"), nil
}

// DecryptState decrypts state content if it's encrypted, with the key
// EncryptionKey returns. Returns the original content if not encrypted.
func DecryptState(content []byte) ([]byte, error) {
	if !IsEncrypted(content) {
		return content, nil
	}
	passphrase, err := EncryptionKey()
	if err != nil {
		return nil, err
	}
	if passphrase == "" {
		return nil, fmt.Errorf("state file is encrypted but %s is not set", KeyHint())
	}
	return DecryptWith(content, passphrase)
}

// DecryptWith decrypts content in either format with passphrase. Content
// that isn't encrypted is returned as it is.
func DecryptWith(content []byte, passphrase string) ([]byte, error) {
	text := string(content)
	switch {
	case strings.HasPrefix(text, encryptedHeaderV2):
		body, err := decodeBody(strings.TrimPrefix(text, encryptedHeaderV2))
		if err != nil {
			return nil, err
		}
		if len(body) < saltSize {
			return nil, fmt.Errorf("ciphertext too short")
		}
		key, err := deriveKey(passphrase, body[:saltSize])
		if err != nil {
			return nil, err
		}
		return open(key, body[saltSize:], v2AAD)
	case strings.HasPrefix(text, encryptedHeaderV1):
		body, err := decodeBody(strings.TrimPrefix(text, encryptedHeaderV1))
		if err != nil {
			return nil, err
		}
		return open(legacyKey(passphrase), body, nil)
	case strings.HasPrefix(text, encryptedPrefix):
		return nil, fmt.Errorf("state is encrypted in a format this version of picklr doesn't know: %q", firstLine(text))
	}
	return content, nil
}

func decodeBody(encoded string) ([]byte, error) {
	body, err := base64.StdEncoding.DecodeString(strings.TrimSpace(encoded))
	if err != nil {
		return nil, fmt.Errorf("failed to decode encrypted state: %w", err)
	}
	return body, nil
}

func open(key, body, aad []byte) ([]byte, error) {
	gcm, err := newGCM(key)
	if err != nil {
		return nil, err
	}
	if len(body) < gcm.NonceSize() {
		return nil, fmt.Errorf("ciphertext too short")
	}
	nonce, ciphertext := body[:gcm.NonceSize()], body[gcm.NonceSize():]
	plaintext, err := gcm.Open(nil, nonce, ciphertext, aad)
	if err != nil {
		return nil, fmt.Errorf("failed to decrypt state (wrong key?): %w", err)
	}
	return plaintext, nil
}

// IsEncrypted checks if state content is encrypted, in any format.
func IsEncrypted(content []byte) bool {
	return strings.HasPrefix(string(content), encryptedPrefix)
}

// EncryptionVersion returns the format of encrypted content: 1, 2, or 0 when
// it isn't encrypted (or the format is unknown).
func EncryptionVersion(content []byte) int {
	switch text := string(content); {
	case strings.HasPrefix(text, encryptedHeaderV2):
		return 2
	case strings.HasPrefix(text, encryptedHeaderV1):
		return 1
	}
	return 0
}

// legacyKey is the v1 key: the passphrase's bytes, zero-padded or truncated
// to 32.
func legacyKey(passphrase string) []byte {
	key := make([]byte, keySize)
	copy(key, passphrase)
	return key
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}
