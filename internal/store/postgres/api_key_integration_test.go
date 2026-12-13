package postgres_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"relay/internal/config"
	"relay/internal/security"
	"relay/internal/store/postgres"
)

func TestStoredAPIKeyCanBeRevealedByItsOwner(t *testing.T) {
	if os.Getenv("AIAPI_RUN_INTEGRATION_TESTS") != "1" {
		t.Skip("set AIAPI_RUN_INTEGRATION_TESTS=1 to run database integration tests")
	}
	ctx := context.Background()
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	store, err := postgres.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	pool, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	var userID, keyID, digest string
	if err := pool.QueryRow(ctx, `
		SELECT u.id,k.id,k.key_digest
		FROM users u JOIN api_keys k ON k.user_id=u.id
		WHERE u.status='active'
		ORDER BY k.created_at
		LIMIT 1`).Scan(&userID, &keyID, &digest); err != nil {
		t.Fatal(err)
	}
	keys, err := store.ListAPIKeys(ctx, userID)
	if err != nil {
		t.Fatal(err)
	}
	if len(keys) == 0 || !keys[0].SecretAvailable {
		t.Fatal("owner key list did not mark the encrypted secret as available")
	}
	encoded, err := json.Marshal(keys)
	if err != nil {
		t.Fatal(err)
	}
	ciphertext, err := store.APIKeyCiphertext(ctx, userID, keyID)
	if err != nil {
		t.Fatal(err)
	}
	cipher, err := security.NewCipher(cfg.EncryptionKey)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := cipher.Decrypt(ciphertext)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(raw, security.APIKeyPrefix) || security.Digest(cfg.KeyHashSecret, raw) != digest {
		t.Fatal("decrypted API key did not match its authentication digest")
	}
	if strings.Contains(string(encoded), "key_ciphertext") || strings.Contains(string(encoded), ciphertext) || strings.Contains(string(encoded), raw) {
		t.Fatal("key list exposed ciphertext or plaintext")
	}
	if _, err := store.APIKeyCiphertext(ctx, "00000000-0000-0000-0000-000000000000", keyID); !errors.Is(err, postgres.ErrNotFound) {
		t.Fatal("a different user could access the encrypted API key")
	}
}
