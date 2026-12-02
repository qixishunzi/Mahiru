package protocol

import (
	"crypto/ecdh"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/google/uuid"
)

// NewUUID returns a random UUIDv4.
func NewUUID() string { return uuid.NewString() }

// NewSecret returns 32 random bytes, base64 (std) encoded. It is the master
// secret of a credential; protocol specific passwords/keys derive from it.
func NewSecret() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.StdEncoding.EncodeToString(b)
}

// Credential is a resolved credential for one protocol.
type Credential struct {
	UUID     string
	Password string // trojan/hy2/anytls/tuic/naive/socks/http password, or SS user key
	Username string // naive/socks/http username
}

// derive returns n bytes derived from the master secret with a label.
func derive(secret, label string, n int) []byte {
	raw, err := base64.StdEncoding.DecodeString(secret)
	if err != nil || len(raw) == 0 {
		raw = []byte(secret)
	}
	h := sha256.New()
	h.Write([]byte("mahiru:" + label + ":"))
	h.Write(raw)
	sum := h.Sum(nil)
	for len(sum) < n {
		sum = append(sum, sum...)
	}
	return sum[:n]
}

// DeriveCredential maps a master credential to protocol fields.
//   - Shadowsocks 2022: Password = base64(key of method length) — the per-user key.
//   - Shadowsocks AEAD: Password = 24 char derived string.
//   - Others: Password = 32 hex chars derived from the secret.
func DeriveCredential(proto, method, identity, uuidStr, secret string) Credential {
	c := Credential{UUID: uuidStr, Username: identity}
	switch proto {
	case "shadowsocks":
		if n := SS2022KeyLen(method); n > 0 {
			c.Password = base64.StdEncoding.EncodeToString(derive(secret, "ss2022", n))
		} else {
			c.Password = base64.RawURLEncoding.EncodeToString(derive(secret, "ss", 18))
		}
	default:
		c.Password = hex.EncodeToString(derive(secret, "pw", 16))
	}
	return c
}

// NewSS2022ServerKey returns a random server PSK for the method.
func NewSS2022ServerKey(method string) (string, error) {
	n := SS2022KeyLen(method)
	if n == 0 {
		return "", fmt.Errorf("%s is not a 2022 method", method)
	}
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(b), nil
}

// SSClientPassword returns the password a client must use: "server:user" for
// 2022 multi-user methods, otherwise the user password.
func SSClientPassword(method, serverKey, userKey string) string {
	if SS2022KeyLen(method) > 0 && serverKey != "" {
		return serverKey + ":" + userKey
	}
	return userKey
}

// RealityKeyPair generates an X25519 key pair encoded the way Xray and
// sing-box expect (base64 raw URL encoding).
func RealityKeyPair() (priv, pub string, err error) {
	k, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return "", "", err
	}
	enc := base64.RawURLEncoding
	return enc.EncodeToString(k.Bytes()), enc.EncodeToString(k.PublicKey().Bytes()), nil
}

// RealityPublicKey derives the public key from a private key.
func RealityPublicKey(priv string) (string, error) {
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(priv, "="))
	if err != nil {
		return "", err
	}
	k, err := ecdh.X25519().NewPrivateKey(raw)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(k.PublicKey().Bytes()), nil
}

// NewShortID returns an 8 byte hex REALITY short id.
func NewShortID() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

// WireGuardKeyPair generates a WireGuard key pair (standard base64).
func WireGuardKeyPair() (priv, pub string, err error) {
	k, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return "", "", err
	}
	return base64.StdEncoding.EncodeToString(k.Bytes()), base64.StdEncoding.EncodeToString(k.PublicKey().Bytes()), nil
}

// WireGuardPublicKey derives a public key from a base64 private key.
func WireGuardPublicKey(priv string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(priv)
	if err != nil {
		return "", err
	}
	k, err := ecdh.X25519().NewPrivateKey(raw)
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(k.PublicKey().Bytes()), nil
}
