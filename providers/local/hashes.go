package local

import (
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
)

// Hashes are the digests of a file's content that local_file and
// local_file_data record, so other resources can reference them (a Lambda
// `codeSha256` takes content_base64sha256).
type Hashes struct {
	MD5          string `json:"content_md5"`
	SHA1         string `json:"content_sha1"`
	SHA256       string `json:"content_sha256"`
	SHA512       string `json:"content_sha512"`
	Base64SHA256 string `json:"content_base64sha256"`
	Base64SHA512 string `json:"content_base64sha512"`
}

func contentHashes(b []byte) Hashes {
	m := md5.Sum(b)
	s1 := sha1.Sum(b)
	s256 := sha256.Sum256(b)
	s512 := sha512.Sum512(b)
	return Hashes{
		MD5:          hex.EncodeToString(m[:]),
		SHA1:         hex.EncodeToString(s1[:]),
		SHA256:       hex.EncodeToString(s256[:]),
		SHA512:       hex.EncodeToString(s512[:]),
		Base64SHA256: base64.StdEncoding.EncodeToString(s256[:]),
		Base64SHA512: base64.StdEncoding.EncodeToString(s512[:]),
	}
}

// hashMap returns the hashes as state attributes.
func (h Hashes) hashMap() map[string]any {
	return map[string]any{
		"content_md5":          h.MD5,
		"content_sha1":         h.SHA1,
		"content_sha256":       h.SHA256,
		"content_sha512":       h.SHA512,
		"content_base64sha256": h.Base64SHA256,
		"content_base64sha512": h.Base64SHA512,
	}
}
