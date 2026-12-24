package state

import (
	"encoding/base64"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEncryptDecrypt_NoKey(t *testing.T) {
	// Without env var, encryption is a no-op
	os.Unsetenv(EncryptionKeyEnvVar)

	content := []byte("version = 1\nserial = 0\n")
	encrypted, err := EncryptState(content)
	require.NoError(t, err)
	assert.Equal(t, content, encrypted) // Should be unchanged

	decrypted, err := DecryptState(content)
	require.NoError(t, err)
	assert.Equal(t, content, decrypted)
}

func TestEncryptDecrypt_WithKey(t *testing.T) {
	os.Setenv(EncryptionKeyEnvVar, "my-super-secret-encryption-key!!")
	defer os.Unsetenv(EncryptionKeyEnvVar)

	content := []byte("version = 1\nserial = 42\nlineage = \"test-uuid\"\n")

	encrypted, err := EncryptState(content)
	require.NoError(t, err)
	assert.NotEqual(t, content, encrypted)
	assert.True(t, IsEncrypted(encrypted))

	decrypted, err := DecryptState(encrypted)
	require.NoError(t, err)
	assert.Equal(t, content, decrypted)
}

func TestIsEncrypted(t *testing.T) {
	assert.True(t, IsEncrypted([]byte("# PICKLR_ENCRYPTED_STATE\nbase64data")))
	assert.False(t, IsEncrypted([]byte("version = 1\n")))
	assert.False(t, IsEncrypted([]byte("")))
}

func TestDecryptState_WrongKey(t *testing.T) {
	os.Setenv(EncryptionKeyEnvVar, "correct-key-for-encryption!!!!!")
	defer os.Unsetenv(EncryptionKeyEnvVar)

	content := []byte("test data")
	encrypted, err := EncryptState(content)
	require.NoError(t, err)

	// Try decrypting with wrong key
	os.Setenv(EncryptionKeyEnvVar, "wrong-key-for-decryption!!!!!!!")
	_, err = DecryptState(encrypted)
	assert.Error(t, err)
}

func TestDecryptState_NoKey(t *testing.T) {
	os.Setenv(EncryptionKeyEnvVar, "some-key-for-testing!!!!!!!!!!!!")
	defer os.Unsetenv(EncryptionKeyEnvVar)

	content := []byte("test data")
	encrypted, err := EncryptState(content)
	require.NoError(t, err)

	// Try decrypting without key
	os.Unsetenv(EncryptionKeyEnvVar)
	_, err = DecryptState(encrypted)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "not set")
}

// encryptV1 writes the first format, as picklr before v0.58 did.
func encryptV1(t *testing.T, content []byte, passphrase string) []byte {
	t.Helper()
	gcm, err := newGCM(legacyKey(passphrase))
	require.NoError(t, err)
	nonce := make([]byte, gcm.NonceSize())
	return []byte(encryptedHeaderV1 + base64.StdEncoding.EncodeToString(gcm.Seal(nonce, nonce, content, nil)) + "\n")
}

func TestEncryptionFormats(t *testing.T) {
	content := []byte("version = 1\nserial = 7\n")

	v2, err := EncryptWith(content, "short")
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(string(v2), "# PICKLR_ENCRYPTED_STATE v2\n"))
	assert.Equal(t, 2, EncryptionVersion(v2))
	assert.True(t, IsEncrypted(v2))
	plain, err := DecryptWith(v2, "short")
	require.NoError(t, err)
	assert.Equal(t, content, plain)

	// v1 used short keys zero-padded as the AES key itself.
	v1 := encryptV1(t, content, "short")
	assert.Equal(t, 1, EncryptionVersion(v1))
	plain, err = DecryptWith(v1, "short\x00")
	require.NoError(t, err, "v1 keys were padded")
	assert.Equal(t, content, plain)

	// Only the first 32 bytes of a v1 key counted; all of a v2 key does.
	long := strings.Repeat("k", 32)
	v2, err = EncryptWith(content, long+"-one")
	require.NoError(t, err)
	_, err = DecryptWith(v2, long+"-two")
	assert.Error(t, err)

	// v1 files are still read with the environment key.
	t.Setenv(EncryptionKeyEnvVar, "legacy-key")
	plain, err = DecryptState(encryptV1(t, content, "legacy-key"))
	require.NoError(t, err)
	assert.Equal(t, content, plain)

	// Each process writes with a random salt, so two processes' files differ
	// even for the same content.
	keyCacheMu.Lock()
	writeSalts = map[string][]byte{}
	keyCacheMu.Unlock()
	a, err := EncryptWith(content, "same")
	require.NoError(t, err)
	keyCacheMu.Lock()
	writeSalts = map[string][]byte{}
	keyCacheMu.Unlock()
	b, err := EncryptWith(content, "same")
	require.NoError(t, err)
	assert.NotEqual(t, a[:40], b[:40], "salts differ")

	_, err = DecryptWith([]byte("# PICKLR_ENCRYPTED_STATE v9\nxx"), "same")
	assert.ErrorContains(t, err, "format this version of picklr doesn't know")
	assert.Equal(t, 0, EncryptionVersion([]byte("version = 1")))
}
