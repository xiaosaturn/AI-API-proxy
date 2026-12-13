package security

import (
	"strings"
	"testing"
)

func TestCipherRoundTripAndTamperDetection(t *testing.T) {
	cipher, err := NewCipher([]byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	encrypted, err := cipher.Encrypt("sk-test-secret-value")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(encrypted, "sk-test") {
		t.Fatal("ciphertext exposes plaintext")
	}
	plaintext, err := cipher.Decrypt(encrypted)
	if err != nil || plaintext != "sk-test-secret-value" {
		t.Fatalf("round trip failed: %q, %v", plaintext, err)
	}
	tampered := encrypted[:len(encrypted)-1] + "A"
	if _, err := cipher.Decrypt(tampered); err == nil {
		t.Fatal("tampered ciphertext was accepted")
	}
}

func TestAPIKeyShapeAndDigest(t *testing.T) {
	raw, prefix, suffix, err := NewAPIKey()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(raw, APIKeyPrefix) || !strings.HasPrefix(raw, prefix) || !strings.HasSuffix(raw, suffix) {
		t.Fatalf("invalid key shape: raw=%q prefix=%q suffix=%q", raw, prefix, suffix)
	}
	first := Digest("a sufficiently long secret", raw)
	second := Digest("a sufficiently long secret", raw)
	if first == "" || first != second || first == Digest("another secret", raw) {
		t.Fatal("HMAC digest behavior is incorrect")
	}
}

func TestPasswordHashVerification(t *testing.T) {
	if _, err := HashPassword("too-short"); err == nil {
		t.Fatal("weak password was accepted")
	}
	if _, err := HashPassword(strings.Repeat("x", 257)); err == nil {
		t.Fatal("oversized password was accepted")
	}
	hash, err := HashPassword("correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	if !VerifyPassword(hash, "correct horse battery staple") {
		t.Fatal("valid password did not verify")
	}
	if VerifyPassword(hash, "incorrect password") {
		t.Fatal("incorrect password verified")
	}
	for _, malformed := range []string{"", "$argon2id$v=19$m=0,t=0,p=0$AA$AA", "$argon2id$v=19$m=999999,t=3,p=2$AA$AA"} {
		if VerifyPassword(malformed, "anything") {
			t.Fatalf("malformed hash verified: %q", malformed)
		}
	}
}
