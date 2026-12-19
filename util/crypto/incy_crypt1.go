package crypto

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
)

// INCY crypt1 public key (K1 = SHA-256 over the public key material shipped with every
// INCY client). crypt1 is deep-link obfuscation, not secrecy: the key is public.
const incyCrypt1KeyHex = "f6d40ea0c8a8899d7c682d09ba0d4165dfe2b3dd45e6bb3e25cb233cf00c2462"

var incyCrypt1Key = mustIncyCrypt1Key()

func mustIncyCrypt1Key() []byte {
	k, err := hex.DecodeString(incyCrypt1KeyHex)
	if err != nil {
		panic(err)
	}
	return k
}

// EncryptForIncy returns the base64url (unpadded) payload of an incy://crypt1/... link for
// the subscription URL. Mirror of github.com/INCY-DEV/incy-link-encoder: AES-256-GCM with a
// random 12-byte IV, plaintext = compact JSON {"url":...,"v":1} (sorted keys, no HTML escape),
// wire = iv || ciphertext || tag.
func EncryptForIncy(url string) (string, error) {
	if url == "" {
		return "", errors.New("empty url")
	}
	return IncyCrypt1WithIV(url, "")
}

// IncyCrypt1WithIV builds the crypt1 payload with a caller-supplied IV (tests only; pass ""
// for a fresh random IV).
func IncyCrypt1WithIV(url, ivHex string) (string, error) {
	payload := map[string]any{"url": url, "v": 1}
	// encoding/json sorts map keys and emits {"url":...,"v":1}.
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(payload); err != nil {
		return "", err
	}
	plaintext := bytes.TrimRight(buf.Bytes(), "\n")

	block, err := aes.NewCipher(incyCrypt1Key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	iv := make([]byte, 12)
	if ivHex != "" {
		decoded, err := hex.DecodeString(ivHex)
		if err != nil || len(decoded) != 12 {
			return "", errors.New("bad iv")
		}
		copy(iv, decoded)
	} else if _, err := rand.Read(iv); err != nil {
		return "", err
	}
	wire := make([]byte, 0, 12+len(plaintext)+16)
	wire = append(wire, iv...)
	wire = gcm.Seal(wire, iv, plaintext, nil)
	return base64.RawURLEncoding.EncodeToString(wire), nil
}
