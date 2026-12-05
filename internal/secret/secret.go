// Package secret seals the credentials sibot keeps in its database (Slack
// tokens, GitHub App private keys) with a master key that lives outside it,
// so a copy of the database alone doesn't give them away.
//
// The master key is never generated implicitly: on a host whose disk doesn't
// survive a restart, a key made at startup would silently replace the old one
// and leave every stored credential unreadable. Generate one with Generate
// (`sibot keygen`) and hand it to sibot through the environment, or keep it
// in Secret Manager and name it there.
package secret

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"strings"
)

const (
	// EnvKeyFile names a file holding the key. It is preferred over EnvKey:
	// the environment leaks into child processes, `docker inspect` and crash
	// reports, while systemd credentials and Docker/Kubernetes secrets are
	// files.
	EnvKeyFile = "SIBOT_MASTER_KEY_FILE"
	// EnvKey holds the key itself, for hosts that can't mount a file.
	EnvKey = "SIBOT_MASTER_KEY"
	// EnvKeySecret names a Secret Manager secret version holding the key
	// (projects/<project>/secrets/<secret>/versions/latest), read at
	// startup, so a machine needs no copy of it.
	EnvKeySecret = "SIBOT_MASTER_KEY_SECRET"
)

const (
	keySize = 32
	idSize  = 8
	// version is the first byte of every sealed value, so the format can
	// change without guessing.
	version byte = 1
)

var (
	ErrNoKey = fmt.Errorf("secret: no master key: run `sibot keygen` and set %s (or %s), or name a Secret Manager secret version in %s", EnvKeyFile, EnvKey, EnvKeySecret)
	// ErrWrongKey means the value was sealed with another master key.
	ErrWrongKey = errors.New("secret: sealed with a different master key")
	// ErrCorrupt means the value isn't one Seal produced, or it was
	// sealed for another purpose (a different aad).
	ErrCorrupt = errors.New("secret: sealed value is corrupt or belongs elsewhere")
)

type Key struct {
	id   [idSize]byte
	aead cipher.AEAD
}

// Generate returns a new master key in the text form Parse reads.
func Generate() string {
	raw := make([]byte, keySize)
	_, _ = rand.Read(raw) // crypto/rand.Read never fails; it crashes the program instead
	return base64.StdEncoding.EncodeToString(raw)
}

// Parse reads a key in the form Generate writes; surrounding whitespace,
// such as a file's trailing newline, is ignored.
func Parse(text string) (*Key, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(text))
	if err != nil {
		return nil, errors.New("secret: master key is not base64")
	}
	if len(raw) != keySize {
		return nil, fmt.Errorf("secret: master key is %d bytes, want %d", len(raw), keySize)
	}
	// Separate keys for sealing and for the ID, so the ID stored next to
	// every value says nothing about the sealing key.
	sealKey, err := hkdf.Key(sha256.New, raw, nil, "sibot secret seal v1", keySize)
	if err != nil {
		return nil, err
	}
	idKey, err := hkdf.Key(sha256.New, raw, nil, "sibot secret key id v1", idSize)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(sealKey)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	k := &Key{aead: aead}
	copy(k.id[:], idKey)
	return k, nil
}

// Load reads the key from the file named by EnvKeyFile, from EnvKey, or
// from the secret version named by EnvKeySecret with accessSecret. Exactly
// one may be set, so it is never unclear which key is in use.
func Load(ctx context.Context, getenv func(string) string, accessSecret func(ctx context.Context, name string) ([]byte, error)) (*Key, error) {
	var set []string
	for _, v := range []string{EnvKeyFile, EnvKey, EnvKeySecret} {
		if getenv(v) != "" {
			set = append(set, v)
		}
	}
	switch {
	case len(set) > 1:
		return nil, fmt.Errorf("secret: %s are set; set only one", strings.Join(set, " and "))
	case len(set) == 0:
		return nil, ErrNoKey
	}
	switch set[0] {
	case EnvKeyFile:
		raw, err := os.ReadFile(getenv(EnvKeyFile))
		if err != nil {
			return nil, fmt.Errorf("secret: read master key: %w", err)
		}
		return Parse(string(raw))
	case EnvKey:
		return Parse(getenv(EnvKey))
	default:
		raw, err := accessSecret(ctx, getenv(EnvKeySecret))
		if err != nil {
			return nil, fmt.Errorf("secret: read master key from Secret Manager: %w", err)
		}
		return Parse(string(raw))
	}
}

// ID identifies the key without revealing it; it is stored with every value
// the key seals.
func (k *Key) ID() string {
	return fmt.Sprintf("%x", k.id)
}

// Seal encrypts plaintext. aad names what the value is for, e.g.
// "bot/<id>/slack_bot_token": Open with any other aad fails, so a sealed
// value copied to another row or column can't be read there.
func (k *Key) Seal(plaintext []byte, aad string) []byte {
	nonce := make([]byte, k.aead.NonceSize())
	_, _ = rand.Read(nonce)
	out := make([]byte, 0, 1+idSize+len(nonce)+len(plaintext)+k.aead.Overhead())
	out = append(out, version)
	out = append(out, k.id[:]...)
	out = append(out, nonce...)
	return k.aead.Seal(out, nonce, plaintext, k.header(aad))
}

// Open decrypts what Seal returned for the same aad.
func (k *Key) Open(sealed []byte, aad string) ([]byte, error) {
	n := k.aead.NonceSize()
	if len(sealed) < 1+idSize+n || sealed[0] != version {
		return nil, ErrCorrupt
	}
	if !bytes.Equal(sealed[1:1+idSize], k.id[:]) {
		return nil, ErrWrongKey
	}
	nonce := sealed[1+idSize : 1+idSize+n]
	plain, err := k.aead.Open(nil, nonce, sealed[1+idSize+n:], k.header(aad))
	if err != nil {
		return nil, ErrCorrupt
	}
	return plain, nil
}

// header binds the format version and key ID into the authentication tag
// along with aad.
func (k *Key) header(aad string) []byte {
	h := make([]byte, 0, 1+idSize+len(aad))
	h = append(h, version)
	h = append(h, k.id[:]...)
	return append(h, aad...)
}
