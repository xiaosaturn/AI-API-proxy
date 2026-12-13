package postgres

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"relay/internal/domain"
)

//go:embed migrations/*.sql
var migrations embed.FS

var ErrNotFound = errors.New("record not found")
var ErrInsufficientBalance = errors.New("insufficient balance")
var ErrInvalidInvitation = errors.New("invalid invitation")
var ErrKeyBusy = errors.New("api key has a request in progress")
var ErrKeyConsumed = errors.New("api key has already been consumed")
var ErrKeyNeedsReconcile = errors.New("api key needs manual reconciliation")
var ErrDuplicateOrderReference = errors.New("duplicate order reference")
var ErrCostLimitExceeded = errors.New("request cost exceeds key limit")
var ErrDuplicateChannelName = errors.New("duplicate channel name")
var ErrPriceSuperseded = errors.New("price has already been superseded")
var ErrInvalidCursor = errors.New("invalid pagination cursor")
var ErrInvalidFilter = errors.New("invalid list filter")
var ErrAdminStatusProtected = errors.New("administrator status is protected")

type Store struct {
	pool *pgxpool.Pool
}

type AuthUser struct {
	domain.User
	PasswordHash string
}

type GatewayKey struct {
	OrganizationID string
	ID             string
	UserID         string
	UserStatus     string
	Status         string
	RPMLimit       int
	ModelAllowlist []string
	ExpiresAt      *time.Time
	SingleUseImage *SingleUseImagePolicy
}

type SingleUseImagePolicy struct {
	State           string
	Model           string
	ImageSize       string
	Quality         string
	ImageCount      int
	OutputFormat    string
	MaxCostMicrousd int64
}

type APIKeyMaterial struct {
	Digest     string
	Prefix     string
	Suffix     string
	Ciphertext string
}

type OpenAIChannel struct {
	ID             string     `json:"id"`
	Name           string     `json:"name"`
	Ciphertext     string     `json:"-"`
	KeyHint        string     `json:"key_hint"`
	BaseURL        string     `json:"base_url"`
	Enabled        bool       `json:"enabled"`
	LastChecked    *time.Time `json:"last_checked_at,omitempty"`
	Healthy        bool       `json:"healthy"`
	Priority       int        `json:"priority"`
	Weight         int        `json:"weight"`
	ModelAllowlist []string   `json:"model_allowlist"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
}

type AuditLog struct {
	ID          string          `json:"id"`
	ActorUserID string          `json:"actor_user_id,omitempty"`
	ActorEmail  string          `json:"actor_email"`
	ActorName   string          `json:"actor_name"`
	Action      string          `json:"action"`
	TargetType  string          `json:"target_type"`
	TargetID    string          `json:"target_id"`
	Metadata    json.RawMessage `json:"metadata"`
	CreatedAt   time.Time       `json:"created_at"`
}

func Open(ctx context.Context, databaseURL string) (*Store, error) {
	config, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, fmt.Errorf("parse database URL: %w", err)
	}
	config.MaxConns = 20
	config.MinConns = 2
	config.MaxConnLifetime = time.Hour
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping database: %w", err)
	}
	return &Store{pool: pool}, nil
}

func (s *Store) Close() { s.pool.Close() }

func (s *Store) Migrate(ctx context.Context) error {
	entries, err := migrations.ReadDir("migrations")
	if err != nil {
		return fmt.Errorf("list migrations: %w", err)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	for _, entry := range entries {
		version := entry.Name()
		var applied bool
		err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE version = $1)`, version).Scan(&applied)
		if err != nil {
			if strings.Contains(err.Error(), "schema_migrations") {
				applied = false
			} else {
				return fmt.Errorf("check migration %s: %w", version, err)
			}
		}
		if applied {
			continue
		}
		body, err := migrations.ReadFile("migrations/" + version)
		if err != nil {
			return fmt.Errorf("read migration %s: %w", version, err)
		}
		tx, err := s.pool.Begin(ctx)
		if err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, string(body)); err == nil {
			_, err = tx.Exec(ctx, `INSERT INTO schema_migrations(version) VALUES($1) ON CONFLICT DO NOTHING`, version)
		}
		if err != nil {
			_ = tx.Rollback(ctx)
			return fmt.Errorf("apply migration %s: %w", version, err)
		}
		if err := tx.Commit(ctx); err != nil {
			return fmt.Errorf("commit migration %s: %w", version, err)
		}
	}
	return nil
}

func scanUser(row pgx.Row) (domain.User, error) {
	var user domain.User
	err := row.Scan(&user.ID, &user.Email, &user.Name, &user.Role, &user.Status, &user.BalanceMicrousd, &user.CreatedAt, &user.OrganizationID)
	return user, err
}

func (s *Store) CreateBootstrapAdmin(ctx context.Context, email, name, passwordHash string) (domain.User, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return domain.User{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	row := tx.QueryRow(ctx, `
		INSERT INTO users(email, name, password_hash, role)
		VALUES($1, $2, $3, 'admin')
		ON CONFLICT(email) DO UPDATE SET email = EXCLUDED.email
		RETURNING id, email, name, role, status, created_at`, email, name, passwordHash)
	var user domain.User
	if err := row.Scan(&user.ID, &user.Email, &user.Name, &user.Role, &user.Status, &user.CreatedAt); err != nil {
		return domain.User{}, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO wallet_accounts(user_id) VALUES($1) ON CONFLICT DO NOTHING`, user.ID); err != nil {
		return domain.User{}, err
	}
	if err := tx.QueryRow(ctx, `SELECT balance_microusd FROM wallet_accounts WHERE user_id=$1`, user.ID).Scan(&user.BalanceMicrousd); err != nil {
		return domain.User{}, err
	}
	return user, tx.Commit(ctx)
}

func (s *Store) CreateBootstrapInvite(ctx context.Context, digest, ciphertext, note string, createdBy string) error {
	var actor any
	if createdBy != "" {
		actor = createdBy
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO invitations(code_digest, code_ciphertext, note, max_uses, created_by)
		VALUES($1, $2, $3, 100, $4)
		ON CONFLICT(code_digest) DO UPDATE
		SET code_ciphertext = COALESCE(invitations.code_ciphertext, EXCLUDED.code_ciphertext)`, digest, ciphertext, note, actor)
	return err
}

func (s *Store) CreateUserWithInvite(ctx context.Context, inviteDigest, email, name, passwordHash string, apiKey APIKeyMaterial) (domain.User, error) {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return domain.User{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var inviteID, inviteNote, organizationID, referrerID string
	if err := tx.QueryRow(ctx, `
		SELECT id,note,COALESCE(organization_id::text,''),COALESCE(referrer_user_id::text,'') FROM invitations
		WHERE code_digest=$1 AND revoked_at IS NULL AND used_count < max_uses AND (expires_at IS NULL OR expires_at > now())
		FOR UPDATE`, inviteDigest).Scan(&inviteID, &inviteNote, &organizationID, &referrerID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.User{}, ErrInvalidInvitation
		}
		return domain.User{}, err
	}
	var referralRules ReferralSettings
	if referrerID != "" {
		var eligible bool
		if err := tx.QueryRow(ctx, `SELECT status='active' AND role='user' AND organization_id IS NULL AND lower(email)<>lower($2) FROM users WHERE id=$1`, referrerID, email).Scan(&eligible); err != nil {
			return domain.User{}, err
		}
		referralRules, err = readReferralSettings(ctx, tx)
		if err != nil {
			return domain.User{}, err
		}
		if !eligible || !referralRules.Enabled {
			return domain.User{}, ErrInvalidInvitation
		}
		inviteNote = ""
	}
	if organizationID != "" {
		if err := organizationScope(ctx, tx, organizationID); err != nil {
			return domain.User{}, err
		}
		var state string
		if err := tx.QueryRow(ctx, `SELECT status FROM organizations WHERE id=$1 FOR UPDATE`, organizationID).Scan(&state); err != nil {
			return domain.User{}, err
		}
		if state != "active" {
			return domain.User{}, ErrInvalidInvitation
		}
		uid, err := createOrganizationUser(ctx, tx, organizationID, "employee", email, name, passwordHash, false, apiKey)
		if err != nil {
			return domain.User{}, err
		}
		if _, err = tx.Exec(ctx, `UPDATE invitations SET used_count=used_count+1 WHERE id=$1`, inviteID); err != nil {
			return domain.User{}, err
		}
		if err = organizationAudit(ctx, tx, organizationID, uid, "member.join", uid, map[string]any{"invitation_id": inviteID}); err != nil {
			return domain.User{}, err
		}
		if err = tx.Commit(ctx); err != nil {
			return domain.User{}, err
		}
		user := domain.User{ID: uid, Email: email, Name: name, Role: "user", Status: "active", OrganizationID: organizationID, CreatedAt: time.Now()}
		err = s.hydrateOrganizationUser(ctx, &user)
		return user, err
	}
	row := tx.QueryRow(ctx, `
		INSERT INTO users(email, name, password_hash, note)
		VALUES($1, $2, $3, $4)
		RETURNING id, email, name, note, role, status, created_at`, email, name, passwordHash, inviteNote)
	var user domain.User
	if err := row.Scan(&user.ID, &user.Email, &user.Name, &user.Note, &user.Role, &user.Status, &user.CreatedAt); err != nil {
		return domain.User{}, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO wallet_accounts(user_id) VALUES($1)`, user.ID); err != nil {
		return domain.User{}, err
	}
	var registrationBonus int64
	if err := tx.QueryRow(ctx, `SELECT registration_bonus_microusd FROM referral_settings WHERE singleton`).Scan(&registrationBonus); err != nil {
		return domain.User{}, err
	}
	if registrationBonus > 0 {
		if _, err := tx.Exec(ctx, `INSERT INTO wallet_funding_lots(user_id,source,original_microusd,remaining_microusd) VALUES($1,'bonus',$2,$2)`, user.ID, registrationBonus); err != nil {
			return domain.User{}, err
		}
		if _, err := tx.Exec(ctx, `UPDATE wallet_accounts SET balance_microusd=$2, referral_funding_initialized=true WHERE user_id=$1`, user.ID, registrationBonus); err != nil {
			return domain.User{}, err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO ledger_entries(user_id,kind,amount_microusd,balance_after_microusd,note,created_by) VALUES($1,'credit',$2,$2,'注册赠送额度',$1)`, user.ID, registrationBonus); err != nil {
			return domain.User{}, err
		}
	} else if _, err := tx.Exec(ctx, `UPDATE wallet_accounts SET referral_funding_initialized=true WHERE user_id=$1`, user.ID); err != nil {
		return domain.User{}, err
	}
	user.BalanceMicrousd = registrationBonus
	var apiKeyID string
	if err := tx.QueryRow(ctx, `
		INSERT INTO api_keys(user_id,name,key_digest,key_prefix,key_suffix,key_ciphertext,rpm_limit)
		VALUES($1,'默认密钥',$2,$3,$4,$5,60)
		RETURNING id`,
		user.ID, apiKey.Digest, apiKey.Prefix, apiKey.Suffix, apiKey.Ciphertext).Scan(&apiKeyID); err != nil {
		return domain.User{}, err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO audit_logs(actor_user_id,action,target_type,target_id,metadata)
		VALUES($1,'api_key.create','api_key',$2,jsonb_build_object('name','默认密钥','automatic',true))`,
		user.ID, apiKeyID); err != nil {
		return domain.User{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE invitations SET used_count=used_count+1 WHERE id=$1`, inviteID); err != nil {
		return domain.User{}, err
	}
	if referrerID != "" {
		if _, err := tx.Exec(ctx, `INSERT INTO referral_relations(referred_user_id,referrer_user_id,invitation_id,rate_ppm,hold_days,expires_at)
		VALUES($1,$2,$3,$4,$5,now()+make_interval(days=>$6))`, user.ID, referrerID, inviteID, referralRules.RatePPM, referralRules.HoldDays, referralRules.WindowDays); err != nil {
			return domain.User{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.User{}, err
	}
	return user, nil
}

func (s *Store) ActiveUserIDsWithoutAPIKeys(ctx context.Context) ([]string, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT u.id
		FROM users u
		WHERE u.status='active'
		  AND NOT EXISTS (SELECT 1 FROM api_keys k WHERE k.user_id=u.id)
		ORDER BY u.created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := make([]string, 0)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (s *Store) EnsureDefaultAPIKey(ctx context.Context, userID string, apiKey APIKeyMaterial) (bool, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := tx.QueryRow(ctx, `SELECT id FROM users WHERE id=$1 AND status='active' FOR UPDATE`, userID).Scan(&userID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, ErrNotFound
		}
		return false, err
	}
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM api_keys WHERE user_id=$1)`, userID).Scan(&exists); err != nil {
		return false, err
	}
	if exists {
		return false, tx.Commit(ctx)
	}
	var apiKeyID string
	if err := tx.QueryRow(ctx, `
		INSERT INTO api_keys(user_id,name,key_digest,key_prefix,key_suffix,key_ciphertext,rpm_limit)
		VALUES($1,'默认密钥',$2,$3,$4,$5,60)
		RETURNING id`,
		userID, apiKey.Digest, apiKey.Prefix, apiKey.Suffix, apiKey.Ciphertext).Scan(&apiKeyID); err != nil {
		return false, err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO audit_logs(actor_user_id,action,target_type,target_id,metadata)
		VALUES($1,'api_key.create','api_key',$2,jsonb_build_object('name','默认密钥','automatic',true))`,
		userID, apiKeyID); err != nil {
		return false, err
	}
	return true, tx.Commit(ctx)
}

func (s *Store) FindAuthUser(ctx context.Context, email string) (AuthUser, error) {
	var user AuthUser
	err := s.pool.QueryRow(ctx, `
		SELECT u.id,u.email,u.name,u.role,u.status,w.balance_microusd,u.created_at,u.password_hash,COALESCE(u.organization_id::text,'')
		FROM users u JOIN wallet_accounts w ON w.user_id=u.id WHERE u.email=$1`, email).
		Scan(&user.ID, &user.Email, &user.Name, &user.Role, &user.Status, &user.BalanceMicrousd, &user.CreatedAt, &user.PasswordHash, &user.OrganizationID)
	if errors.Is(err, pgx.ErrNoRows) {
		return AuthUser{}, ErrNotFound
	}
	if err == nil && user.OrganizationID != "" {
		err = s.hydrateOrganizationUser(ctx, &user.User)
	}
	return user, err
}

func (s *Store) CreateSession(ctx context.Context, userID, digest string, expiresAt time.Time) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO sessions(user_id,token_digest,expires_at) VALUES($1,$2,$3)`, userID, digest, expiresAt)
	return err
}

func (s *Store) UserBySession(ctx context.Context, digest string) (domain.User, error) {
	user, err := scanUser(s.pool.QueryRow(ctx, `
		SELECT u.id,u.email,u.name,u.role,u.status,w.balance_microusd,u.created_at,COALESCE(u.organization_id::text,'')
		FROM sessions s JOIN users u ON u.id=s.user_id JOIN wallet_accounts w ON w.user_id=u.id
		WHERE s.token_digest=$1 AND s.expires_at > now()`, digest))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.User{}, ErrNotFound
	}
	if err == nil && user.OrganizationID != "" {
		err = s.hydrateOrganizationUser(ctx, &user)
	}
	return user, err
}

func (s *Store) DeleteSession(ctx context.Context, digest string) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM sessions WHERE token_digest=$1`, digest)
	return err
}

func (s *Store) CreateAPIKey(ctx context.Context, userID, name, digest, prefix, suffix, ciphertext string, rpm int) (domain.APIKey, error) {
	var key domain.APIKey
	err := s.pool.QueryRow(ctx, `
		INSERT INTO api_keys(user_id,name,key_digest,key_prefix,key_suffix,key_ciphertext,rpm_limit)
		VALUES($1,$2,$3,$4,$5,$6,$7)
		RETURNING id,name,key_prefix,key_suffix,status,rpm_limit,last_used_at,expires_at,created_at`,
		userID, name, digest, prefix, suffix, ciphertext, rpm).
		Scan(&key.ID, &key.Name, &key.Prefix, &key.Suffix, &key.Status, &key.RPMLimit, &key.LastUsedAt, &key.ExpiresAt, &key.CreatedAt)
	return key, err
}

func (s *Store) ListAPIKeys(ctx context.Context, userID string) ([]domain.APIKey, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id,name,key_prefix,key_suffix,status,rpm_limit,last_used_at,expires_at,created_at,
		       key_ciphertext IS NOT NULL AND key_ciphertext <> ''
		FROM api_keys k
		WHERE user_id=$1
		  AND NOT EXISTS (SELECT 1 FROM single_use_image_keys sik WHERE sik.api_key_id=k.id)
		ORDER BY created_at DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	keys := make([]domain.APIKey, 0)
	for rows.Next() {
		var key domain.APIKey
		if err := rows.Scan(&key.ID, &key.Name, &key.Prefix, &key.Suffix, &key.Status, &key.RPMLimit, &key.LastUsedAt, &key.ExpiresAt, &key.CreatedAt, &key.SecretAvailable); err != nil {
			return nil, err
		}
		keys = append(keys, key)
	}
	return keys, rows.Err()
}

func (s *Store) APIKeyCiphertext(ctx context.Context, userID, keyID string) (string, error) {
	var ciphertext *string
	err := s.pool.QueryRow(ctx, `
		SELECT key_ciphertext FROM api_keys WHERE id=$1 AND user_id=$2`, keyID, userID).
		Scan(&ciphertext)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	if ciphertext == nil || *ciphertext == "" {
		return "", ErrNotFound
	}
	return *ciphertext, nil
}

func (s *Store) RevokeAPIKey(ctx context.Context, userID, keyID string) error {
	result, err := s.pool.Exec(ctx, `
		UPDATE api_keys k SET status='revoked',revoked_at=now()
		WHERE id=$1 AND user_id=$2 AND status='active'
		  AND NOT EXISTS (SELECT 1 FROM single_use_image_keys s WHERE s.api_key_id=k.id)`, keyID, userID)
	if err == nil && result.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

func (s *Store) GatewayKeyByDigest(ctx context.Context, digest string) (GatewayKey, error) {
	var key GatewayKey
	var singleState, singleModel, singleSize, singleQuality, singleFormat *string
	var singleCount *int
	var singleMaxCost *int64
	err := s.pool.QueryRow(ctx, `
		SELECT k.id,k.user_id,u.status,k.status,k.rpm_limit,k.model_allowlist,k.expires_at,
		       s.state,s.model,s.image_size,s.quality,s.image_count,s.output_format,s.max_cost_microusd,COALESCE(k.organization_id::text,'')
		FROM api_keys k
		JOIN users u ON u.id=k.user_id
		LEFT JOIN single_use_image_keys s ON s.api_key_id=k.id
		WHERE k.key_digest=$1`, digest).
		Scan(&key.ID, &key.UserID, &key.UserStatus, &key.Status, &key.RPMLimit, &key.ModelAllowlist, &key.ExpiresAt,
			&singleState, &singleModel, &singleSize, &singleQuality, &singleCount, &singleFormat, &singleMaxCost, &key.OrganizationID)
	if errors.Is(err, pgx.ErrNoRows) {
		return GatewayKey{}, ErrNotFound
	}
	if err == nil && singleState != nil {
		key.SingleUseImage = &SingleUseImagePolicy{
			State: *singleState, Model: *singleModel, ImageSize: *singleSize, Quality: *singleQuality,
			ImageCount: *singleCount, OutputFormat: *singleFormat, MaxCostMicrousd: *singleMaxCost,
		}
	}
	return key, err
}

func (s *Store) TouchAPIKey(ctx context.Context, id string) {
	_, _ = s.pool.Exec(ctx, `UPDATE api_keys SET last_used_at=now() WHERE id=$1`, id)
}
