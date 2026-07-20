package vendorhosting

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

// This file adds SECURE in-chat capture of a vendor's payment provider token:
// the vendor pastes their Stripe provider token to their own bot, we ENCRYPT it
// (AES-256-GCM with a key held only in the environment / Secret Manager, never
// in the datastore) and store the ciphertext as the opaque ProviderTokenRef
// ("enc:<b64>"). Resolution decrypts with the same key. So the vendor record
// holds ciphertext, not the raw token, and a DB leak alone cannot reveal it.
//
// Refs therefore come in two shapes, both handled by NewResolver:
//   - "enc:<base64url>"  → AES-GCM ciphertext (in-chat self-connect)
//   - "<NAME>" / "env:<NAME>" → environment variable (ops / admin onboarding)

const encRefPrefix = "enc:"

// ErrNoSecretKey means BOOKIUS_SECRET_KEY is unset/invalid, so encrypted
// secrets can neither be created nor read (in-chat connect is unavailable).
var ErrNoSecretKey = errors.New("vendorhosting: BOOKIUS_SECRET_KEY not configured")

// SecretEncryptor encrypts a plaintext secret into an opaque, storable ref.
type SecretEncryptor interface {
	Encrypt(plaintext string) (ref string, err error)
}

// aesSecretBox encrypts/decrypts with an AES-256-GCM key.
type aesSecretBox struct {
	gcm cipher.AEAD
}

// keyFromEnv loads the 32-byte AES key from BOOKIUS_SECRET_KEY (hex, 64 chars).
func keyFromEnv() ([]byte, error) {
	raw := os.Getenv("BOOKIUS_SECRET_KEY")
	if raw == "" {
		return nil, ErrNoSecretKey
	}
	key, err := hex.DecodeString(strings.TrimSpace(raw))
	if err != nil || len(key) != 32 {
		return nil, fmt.Errorf("%w: expected 64 hex chars (32 bytes)", ErrNoSecretKey)
	}
	return key, nil
}

// newAESSecretBox builds the box from the env key, or nil (with an error) when
// no valid key is configured.
func newAESSecretBox() (*aesSecretBox, error) {
	key, err := keyFromEnv()
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &aesSecretBox{gcm: gcm}, nil
}

// Encrypt returns an "enc:"-prefixed base64url ciphertext ref for plaintext.
func (b *aesSecretBox) Encrypt(plaintext string) (string, error) {
	if plaintext == "" {
		return "", errors.New("vendorhosting: empty secret")
	}
	nonce := make([]byte, b.gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	sealed := b.gcm.Seal(nonce, nonce, []byte(plaintext), nil)
	return encRefPrefix + base64.RawURLEncoding.EncodeToString(sealed), nil
}

// decrypt reverses Encrypt for an "enc:"-prefixed ref.
func (b *aesSecretBox) decrypt(ref string) (string, error) {
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(ref, encRefPrefix))
	if err != nil {
		return "", fmt.Errorf("vendorhosting: bad encrypted ref: %w", err)
	}
	ns := b.gcm.NonceSize()
	if len(raw) < ns {
		return "", errors.New("vendorhosting: encrypted ref too short")
	}
	plaintext, err := b.gcm.Open(nil, raw[:ns], raw[ns:], nil)
	if err != nil {
		return "", fmt.Errorf("vendorhosting: decrypt failed: %w", err)
	}
	return string(plaintext), nil
}

// resolver dispatches by ref shape: encrypted refs decrypt via the box; all
// other refs resolve as environment variables (backward compatible).
type Resolver struct {
	box *aesSecretBox // nil when no key is configured
	env EnvSecretResolver
}

// NewResolver builds the composite resolver used by hosting. It is also the
// SecretEncryptor for the in-chat connect flow (Encrypt errors with
// ErrNoSecretKey when no key is configured). Safe with no key: env refs still
// resolve; encrypted refs error.
func NewResolver() *Resolver {
	box, _ := newAESSecretBox() // nil if unconfigured — env refs still work
	return &Resolver{box: box}
}

// Resolve implements SecretResolver.
func (r *Resolver) Resolve(ctx context.Context, ref string) (string, error) {
	if strings.HasPrefix(ref, encRefPrefix) {
		if r.box == nil {
			return "", ErrNoSecretKey
		}
		return r.box.decrypt(ref)
	}
	return r.env.Resolve(ctx, strings.TrimPrefix(ref, "env:"))
}

// Encrypt implements SecretEncryptor. Errors with ErrNoSecretKey when no key is
// configured (the in-chat connect flow then tells the vendor payments can't be
// self-connected yet).
func (r *Resolver) Encrypt(plaintext string) (string, error) {
	if r.box == nil {
		return "", ErrNoSecretKey
	}
	return r.box.Encrypt(plaintext)
}

var (
	_ SecretResolver  = (*Resolver)(nil)
	_ SecretEncryptor = (*Resolver)(nil)
)
