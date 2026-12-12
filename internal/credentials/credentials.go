// Package credentials protects UI-supplied provider credentials with operator
// keys. Neither ciphertext nor plaintext belongs in a settings projection.
package credentials

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"os"
	"strings"
)

var ErrKey = errors.New("provider credential key unavailable; configure FREEFSM_CREDENTIAL_KEYS with the original operator key")
var ErrReview = errors.New("unrecognized provider credential requires explicit review; stop service and run -credentials inventory with the installation configuration")

const namespace = "aesgcm:"
const prefix = namespace + "v1:"

// CouldBeEnvelope is a guard against treating ciphertext as historical
// plaintext, not evidence that an unmarked value actually came from v0.7.
// The exact wire namespace (including future formats) is always reserved.
func CouldBeEnvelope(value string) bool {
	if strings.HasPrefix(value, namespace) {
		return true
	}
	suffix, resembles := strings.CutPrefix(strings.ToLower(strings.TrimSpace(value)), namespace)
	if !resembles {
		return false
	}
	// A case/whitespace lookalike followed by a short bare literal such as
	// " AESGCM:mail" has neither a version slot nor room for even an empty
	// AES-GCM payload (12-byte nonce + 16-byte tag). It may be reviewed as
	// plaintext. Preserve truncated version markers and ambiguous payloads.
	versionLike := len(suffix) >= 2 && suffix[0] == 'v' && suffix[1] >= '0' && suffix[1] <= '9'
	return suffix == "" || versionLike || strings.Contains(suffix, ":") || len(suffix) >= 12+16
}

// ValidateConfiguration permits an unconfigured optional provider, but rejects
// a malformed operator key ring before traffic is served.
func ValidateConfiguration() error {
	if os.Getenv("FREEFSM_CREDENTIAL_KEYS") == "" {
		return nil
	}
	_, err := keys()
	return err
}

func keys() ([]cipher.AEAD, error) {
	raw := os.Getenv("FREEFSM_CREDENTIAL_KEYS")
	if raw == "" {
		return nil, ErrKey
	}
	var result []cipher.AEAD
	for _, part := range strings.Split(raw, ",") {
		b, e := base64.StdEncoding.DecodeString(strings.TrimSpace(part))
		if e != nil || len(b) != 32 {
			return nil, ErrKey
		}
		block, e := aes.NewCipher(b)
		if e != nil {
			return nil, ErrKey
		}
		a, e := cipher.NewGCM(block)
		if e != nil {
			return nil, ErrKey
		}
		result = append(result, a)
	}
	return result, nil
}

func Seal(value string) (string, error) {
	if value == "" {
		return "", nil
	}
	ring, err := keys()
	if err != nil {
		return "", err
	}
	a := ring[0]
	nonce := make([]byte, a.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", ErrKey
	}
	data := a.Seal(nonce, nonce, []byte(value), []byte("freefsm:smtp-password:v1"))
	return prefix + base64.RawStdEncoding.EncodeToString(data), nil
}

func Open(value string) (string, error) {
	plain, err := decrypt(value, false)
	return string(plain), err
}

// OpenActive verifies a value without falling back to any retirement keys.
func OpenActive(value string) (string, error) {
	plain, err := decrypt(value, true)
	return string(plain), err
}

// Verify authenticates a stored envelope without returning a plaintext string.
func Verify(value string) error {
	plain, err := decrypt(value, false)
	clear(plain)
	return err
}

func decrypt(value string, activeOnly bool) ([]byte, error) {
	if value == "" {
		return nil, nil
	}
	if !strings.HasPrefix(value, prefix) {
		return nil, ErrReview
	}
	ring, err := keys()
	if err != nil {
		return nil, err
	}
	data, err := base64.RawStdEncoding.DecodeString(strings.TrimPrefix(value, prefix))
	if err != nil {
		return nil, ErrReview
	}
	if activeOnly {
		ring = ring[:1]
	}
	// All ring entries use the same AES-GCM parameters. Open may overwrite
	// its destination on failure; keep the input intact for the next key.
	size := len(data) - ring[0].NonceSize() - ring[0].Overhead()
	if size < 0 {
		return nil, ErrReview
	}
	out := make([]byte, 0, size)
	for _, a := range ring {
		plain, e := a.Open(out, data[:a.NonceSize()], data[a.NonceSize():], []byte("freefsm:smtp-password:v1"))
		if e == nil {
			return plain, nil
		}
	}
	return nil, ErrKey
}
