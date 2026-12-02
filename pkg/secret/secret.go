// Package secret provides authenticated encryption for sensitive values at
// rest (AES-256-GCM) and GORM column types that transparently encrypt.
//
// Ciphertext format: "v<keyVersion>:" + base64url(nonce || ciphertext).
package secret

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"database/sql/driver"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// Masked is what secret values look like in API output.
const Masked = "******"

// Keyring holds the current key and older keys for decryption.
type Keyring struct {
	current int
	keys    map[int]cipher.AEAD
}

var (
	defaultMu sync.RWMutex
	defaultKR *Keyring
)

// NewKeyring builds a keyring. keys maps version -> 32 byte key; current is the
// version used for encryption.
func NewKeyring(current int, keys map[int][]byte) (*Keyring, error) {
	kr := &Keyring{current: current, keys: map[int]cipher.AEAD{}}
	for v, k := range keys {
		if len(k) != 32 {
			return nil, fmt.Errorf("secret: key v%d must be 32 bytes", v)
		}
		blk, err := aes.NewCipher(k)
		if err != nil {
			return nil, err
		}
		aead, err := cipher.NewGCM(blk)
		if err != nil {
			return nil, err
		}
		kr.keys[v] = aead
	}
	if _, ok := kr.keys[current]; !ok {
		return nil, errors.New("secret: current key version missing")
	}
	return kr, nil
}

// SetDefault installs the process-wide keyring used by the column types.
func SetDefault(kr *Keyring) {
	defaultMu.Lock()
	defaultKR = kr
	defaultMu.Unlock()
}

// Default returns the process-wide keyring (nil if not set).
func Default() *Keyring {
	defaultMu.RLock()
	defer defaultMu.RUnlock()
	return defaultKR
}

// Encrypt encrypts plaintext with the current key.
func (k *Keyring) Encrypt(plain []byte) (string, error) {
	aead := k.keys[k.current]
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	ct := aead.Seal(nonce, nonce, plain, []byte("mahiru"))
	return "v" + strconv.Itoa(k.current) + ":" + base64.RawURLEncoding.EncodeToString(ct), nil
}

// Decrypt reverses Encrypt.
func (k *Keyring) Decrypt(s string) ([]byte, error) {
	if !strings.HasPrefix(s, "v") {
		return nil, errors.New("secret: not an encrypted value")
	}
	colon := strings.IndexByte(s, ':')
	if colon < 0 {
		return nil, errors.New("secret: malformed value")
	}
	ver, err := strconv.Atoi(s[1:colon])
	if err != nil {
		return nil, errors.New("secret: malformed version")
	}
	aead, ok := k.keys[ver]
	if !ok {
		return nil, fmt.Errorf("secret: unknown key version %d", ver)
	}
	raw, err := base64.RawURLEncoding.DecodeString(s[colon+1:])
	if err != nil {
		return nil, errors.New("secret: malformed base64")
	}
	if len(raw) < aead.NonceSize() {
		return nil, errors.New("secret: ciphertext too short")
	}
	return aead.Open(nil, raw[:aead.NonceSize()], raw[aead.NonceSize():], []byte("mahiru"))
}

// IsEncrypted reports whether s looks like an encrypted value.
func IsEncrypted(s string) bool {
	if len(s) < 4 || s[0] != 'v' {
		return false
	}
	c := strings.IndexByte(s, ':')
	if c < 2 {
		return false
	}
	_, err := strconv.Atoi(s[1:c])
	return err == nil
}

// LoadOrCreateKeyFile reads a base64 key from path or creates one with 0600
// permissions. Returns the raw 32 byte key.
func LoadOrCreateKeyFile(path string) ([]byte, error) {
	if b, err := os.ReadFile(path); err == nil {
		return DecodeKey(strings.TrimSpace(string(b)))
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	enc := base64.StdEncoding.EncodeToString(key)
	if err := os.WriteFile(path, []byte(enc+"\n"), 0o600); err != nil {
		return nil, err
	}
	return key, nil
}

// DecodeKey accepts a base64 (std or url) encoded 32 byte key.
func DecodeKey(s string) ([]byte, error) {
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if b, err := enc.DecodeString(s); err == nil && len(b) == 32 {
			return b, nil
		}
	}
	return nil, errors.New("secret: key must be base64 encoded 32 bytes")
}

// DeriveKey derives a 32 byte key from material using SHA-256 with a label.
// Used for sub-keys (e.g. HMAC keys) that must not reuse the master key.
func DeriveKey(master []byte, label string) []byte {
	h := sha256.New()
	h.Write([]byte("mahiru-derive:" + label + ":"))
	h.Write(master)
	return h.Sum(nil)
}

// String is a string column encrypted at rest. In JSON it is rendered as
// Masked when non-empty; decoding JSON sets the plaintext.
type String string

// Plain returns the plaintext.
func (s String) Plain() string { return string(s) }

// IsSet reports whether the value is non-empty.
func (s String) IsSet() bool { return s != "" }

// Value implements driver.Valuer.
func (s String) Value() (driver.Value, error) {
	if s == "" {
		return "", nil
	}
	kr := Default()
	if kr == nil {
		return nil, errors.New("secret: keyring not initialised")
	}
	return kr.Encrypt([]byte(s))
}

// Scan implements sql.Scanner.
func (s *String) Scan(src any) error {
	var str string
	switch v := src.(type) {
	case nil:
		*s = ""
		return nil
	case string:
		str = v
	case []byte:
		str = string(v)
	default:
		return fmt.Errorf("secret: cannot scan %T", src)
	}
	if str == "" {
		*s = ""
		return nil
	}
	kr := Default()
	if kr == nil {
		return errors.New("secret: keyring not initialised")
	}
	p, err := kr.Decrypt(str)
	if err != nil {
		return err
	}
	*s = String(p)
	return nil
}

// MarshalJSON masks the value.
func (s String) MarshalJSON() ([]byte, error) {
	if s == "" {
		return []byte(`""`), nil
	}
	return []byte(`"` + Masked + `"`), nil
}

// UnmarshalJSON accepts plaintext.
func (s *String) UnmarshalJSON(b []byte) error {
	var v string
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	*s = String(v)
	return nil
}

// GormDataType tells GORM the column type.
func (String) GormDataType() string { return "text" }

// JSON is a JSON document encrypted at rest. Unlike String it is marshalled
// as its plain value in API output; callers must redact it explicitly.
type JSON[T any] struct {
	V T
}

// Value implements driver.Valuer.
func (j JSON[T]) Value() (driver.Value, error) {
	b, err := json.Marshal(j.V)
	if err != nil {
		return nil, err
	}
	kr := Default()
	if kr == nil {
		return nil, errors.New("secret: keyring not initialised")
	}
	return kr.Encrypt(b)
}

// Scan implements sql.Scanner.
func (j *JSON[T]) Scan(src any) error {
	var str string
	switch v := src.(type) {
	case nil:
		var zero T
		j.V = zero
		return nil
	case string:
		str = v
	case []byte:
		str = string(v)
	default:
		return fmt.Errorf("secret: cannot scan %T", src)
	}
	if str == "" {
		var zero T
		j.V = zero
		return nil
	}
	kr := Default()
	if kr == nil {
		return errors.New("secret: keyring not initialised")
	}
	p, err := kr.Decrypt(str)
	if err != nil {
		return err
	}
	return json.Unmarshal(p, &j.V)
}

// MarshalJSON renders the inner value.
func (j JSON[T]) MarshalJSON() ([]byte, error) { return json.Marshal(j.V) }

// UnmarshalJSON decodes the inner value.
func (j *JSON[T]) UnmarshalJSON(b []byte) error {
	var v T
	if string(b) != "null" {
		if err := json.Unmarshal(b, &v); err != nil {
			return err
		}
	}
	j.V = v
	return nil
}

// GormDataType tells GORM the column type.
func (JSON[T]) GormDataType() string { return "text" }
