package security

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"
)

const (
	APIKeyPrefix  = "rly_live_"
	SessionPrefix = "rly_session_"
)

type Cipher struct {
	gcm cipher.AEAD
}

func NewCipher(key []byte) (*Cipher, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("create AES cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("create GCM: %w", err)
	}
	return &Cipher{gcm: gcm}, nil
}

func (c *Cipher) Encrypt(plaintext string) (string, error) {
	if strings.TrimSpace(plaintext) == "" {
		return "", errors.New("cannot encrypt an empty secret")
	}
	nonce := make([]byte, c.gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", fmt.Errorf("create nonce: %w", err)
	}
	ciphertext := c.gcm.Seal(nil, nonce, []byte(plaintext), nil)
	payload := append(nonce, ciphertext...)
	return base64.RawURLEncoding.EncodeToString(payload), nil
}

func (c *Cipher) Decrypt(encoded string) (string, error) {
	payload, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return "", fmt.Errorf("decode secret: %w", err)
	}
	if len(payload) < c.gcm.NonceSize() {
		return "", errors.New("encrypted secret is too short")
	}
	nonce, ciphertext := payload[:c.gcm.NonceSize()], payload[c.gcm.NonceSize():]
	plaintext, err := c.gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return "", fmt.Errorf("decrypt secret: %w", err)
	}
	return string(plaintext), nil
}

func Digest(secret, value string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(value))
	return hex.EncodeToString(mac.Sum(nil))
}

func NewAPIKey() (raw, prefix, suffix string, err error) {
	random, err := randomURLSafe(32)
	if err != nil {
		return "", "", "", err
	}
	raw = APIKeyPrefix + random
	prefix = raw[:min(16, len(raw))]
	suffix = raw[max(0, len(raw)-4):]
	return raw, prefix, suffix, nil
}

func NewSessionToken() (string, error) {
	random, err := randomURLSafe(32)
	if err != nil {
		return "", err
	}
	return SessionPrefix + random, nil
}

func NewInviteCode() (string, error) {
	random, err := randomURLSafe(18)
	if err != nil {
		return "", err
	}
	return "invite_" + random, nil
}

func NewCSRFToken() (string, error) {
	return randomURLSafe(24)
}

func randomURLSafe(size int) (string, error) {
	value := make([]byte, size)
	if _, err := io.ReadFull(rand.Reader, value); err != nil {
		return "", fmt.Errorf("read random bytes: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(value), nil
}
