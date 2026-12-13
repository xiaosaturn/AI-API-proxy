package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"relay/internal/domain"
)

type Invitation struct {
	ID             string
	CodeCiphertext string
	Note           string
	MaxUses        int
	UsedCount      int
	ExpiresAt      *time.Time
	CreatedByEmail string
	CreatedAt      time.Time
}

const openAIChannelColumns = `id,name,api_key_ciphertext,key_hint,base_url,enabled,priority,weight,model_allowlist,
	last_checked_at,last_healthy,created_at,updated_at`

func scanOpenAIChannel(row pgx.Row) (OpenAIChannel, error) {
	var channel OpenAIChannel
	err := row.Scan(&channel.ID, &channel.Name, &channel.Ciphertext, &channel.KeyHint, &channel.BaseURL,
		&channel.Enabled, &channel.Priority, &channel.Weight, &channel.ModelAllowlist, &channel.LastChecked, &channel.Healthy,
		&channel.CreatedAt, &channel.UpdatedAt)
	return channel, err
}

func channelWriteError(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return ErrDuplicateChannelName
	}
	return err
}

func (s *Store) CreateOpenAIChannel(ctx context.Context, channel OpenAIChannel) (OpenAIChannel, error) {
	created, err := scanOpenAIChannel(s.pool.QueryRow(ctx, `
		INSERT INTO openai_channels(name,api_key_ciphertext,key_hint,base_url,enabled,priority,weight,model_allowlist)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8)
		RETURNING `+openAIChannelColumns,
		channel.Name, channel.Ciphertext, channel.KeyHint, channel.BaseURL, channel.Enabled, channel.Priority, channel.Weight, channel.ModelAllowlist))
	return created, channelWriteError(err)
}

func (s *Store) UpdateOpenAIChannel(ctx context.Context, channel OpenAIChannel) (OpenAIChannel, error) {
	updated, err := scanOpenAIChannel(s.pool.QueryRow(ctx, `
		UPDATE openai_channels
		SET name=$2,api_key_ciphertext=$3,key_hint=$4,base_url=$5,enabled=$6,priority=$7,
		    weight=$8,model_allowlist=$9,updated_at=now()
		WHERE id=$1
		RETURNING `+openAIChannelColumns,
		channel.ID, channel.Name, channel.Ciphertext, channel.KeyHint, channel.BaseURL, channel.Enabled,
		channel.Priority, channel.Weight, channel.ModelAllowlist))
	if errors.Is(err, pgx.ErrNoRows) {
		return OpenAIChannel{}, ErrNotFound
	}
	return updated, channelWriteError(err)
}

func (s *Store) OpenAIChannelByID(ctx context.Context, id string) (OpenAIChannel, error) {
	channel, err := scanOpenAIChannel(s.pool.QueryRow(ctx, `SELECT `+openAIChannelColumns+` FROM openai_channels WHERE id=$1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return OpenAIChannel{}, ErrNotFound
	}
	return channel, err
}

func (s *Store) ListOpenAIChannels(ctx context.Context) ([]OpenAIChannel, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+openAIChannelColumns+` FROM openai_channels ORDER BY priority,created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	channels := make([]OpenAIChannel, 0)
	for rows.Next() {
		channel, err := scanOpenAIChannel(rows)
		if err != nil {
			return nil, err
		}
		channels = append(channels, channel)
	}
	return channels, rows.Err()
}

func (s *Store) OpenAIChannelForModel(ctx context.Context, model string) (OpenAIChannel, error) {
	channels, err := s.OpenAIChannelsForModel(ctx, model)
	if err != nil {
		return OpenAIChannel{}, err
	}
	if len(channels) == 0 {
		return OpenAIChannel{}, ErrNotFound
	}
	return channels[0], nil
}

// OpenAIChannelsForModel returns all enabled channels that can serve model.
// The stable priority order is only the input order: the gateway selects the
// primary channel by weight and uses priority for bounded failover.
func (s *Store) OpenAIChannelsForModel(ctx context.Context, model string) ([]OpenAIChannel, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT `+openAIChannelColumns+`
		FROM openai_channels
		WHERE enabled=true
		  AND (cardinality(model_allowlist)=0 OR $1=ANY(model_allowlist))
		ORDER BY priority,created_at`, model)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	channels := make([]OpenAIChannel, 0)
	for rows.Next() {
		channel, err := scanOpenAIChannel(rows)
		if err != nil {
			return nil, err
		}
		channels = append(channels, channel)
	}
	return channels, rows.Err()
}

func (s *Store) DeleteOpenAIChannel(ctx context.Context, id string) error {
	result, err := s.pool.Exec(ctx, `DELETE FROM openai_channels WHERE id=$1`, id)
	if err == nil && result.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

func (s *Store) SetOpenAIHealth(ctx context.Context, id string, healthy bool) error {
	result, err := s.pool.Exec(ctx, `UPDATE openai_channels SET last_checked_at=now(),last_healthy=$2 WHERE id=$1`, id, healthy)
	if err == nil && result.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

func (s *Store) CreateModelPrice(ctx context.Context, price domain.ModelPrice) (domain.ModelPrice, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return domain.ModelPrice{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if price.Active {
		query := `UPDATE model_prices SET active=false WHERE model=$1 AND price_type=$2 AND active=true`
		args := []any{price.Model, price.PriceType}
		if price.PriceType == "image" {
			query += ` AND image_size=$3 AND image_quality=$4`
			args = append(args, price.ImageSize, price.ImageQuality)
		}
		if _, err := tx.Exec(ctx, query, args...); err != nil {
			return domain.ModelPrice{}, err
		}
	}
	err = tx.QueryRow(ctx, `
		INSERT INTO model_prices(model,price_type,input_per_million_microusd,cached_input_per_million_microusd,
			output_per_million_microusd,long_context_threshold_tokens,long_context_input_per_million_microusd,
			long_context_cached_input_per_million_microusd,long_context_output_per_million_microusd,
			image_per_unit_microusd,image_size,image_quality,multiplier_ppm,active)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)
		RETURNING `+modelPriceColumns,
		price.Model, price.PriceType, price.InputPerMillionMicrousd, price.CachedInputPerMillionMicrousd,
		price.OutputPerMillionMicrousd, price.LongContextThresholdTokens,
		price.LongContextInputPerMillionMicrousd, price.LongContextCachedInputPerMillionMicrousd,
		price.LongContextOutputPerMillionMicrousd, price.ImagePerUnitMicrousd, price.ImageSize,
		price.ImageQuality, price.MultiplierPPM, price.Active).
		Scan(modelPriceScanTargets(&price)...)
	if err != nil {
		return domain.ModelPrice{}, err
	}
	return price, tx.Commit(ctx)
}

const modelPriceColumns = `id,model,price_type,input_per_million_microusd,cached_input_per_million_microusd,
	output_per_million_microusd,long_context_threshold_tokens,long_context_input_per_million_microusd,
	long_context_cached_input_per_million_microusd,long_context_output_per_million_microusd,
	image_per_unit_microusd,image_size,image_quality,multiplier_ppm,active,created_at`

func modelPriceScanTargets(price *domain.ModelPrice) []any {
	return []any{&price.ID, &price.Model, &price.PriceType, &price.InputPerMillionMicrousd,
		&price.CachedInputPerMillionMicrousd, &price.OutputPerMillionMicrousd,
		&price.LongContextThresholdTokens, &price.LongContextInputPerMillionMicrousd,
		&price.LongContextCachedInputPerMillionMicrousd, &price.LongContextOutputPerMillionMicrousd,
		&price.ImagePerUnitMicrousd, &price.ImageSize, &price.ImageQuality,
		&price.MultiplierPPM, &price.Active, &price.CreatedAt}
}

func (s *Store) ActiveModelPrice(ctx context.Context, model string) (domain.ModelPrice, error) {
	var price domain.ModelPrice
	err := s.pool.QueryRow(ctx, `SELECT `+modelPriceColumns+`
		FROM model_prices WHERE model=$1 AND price_type='text' AND active=true
		ORDER BY created_at DESC LIMIT 1`, model).Scan(modelPriceScanTargets(&price)...)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ModelPrice{}, ErrNotFound
	}
	return price, err
}

func (s *Store) ModelPriceByID(ctx context.Context, id string) (domain.ModelPrice, error) {
	var price domain.ModelPrice
	err := s.pool.QueryRow(ctx, `SELECT `+modelPriceColumns+` FROM model_prices WHERE id=$1`, id).
		Scan(modelPriceScanTargets(&price)...)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ModelPrice{}, ErrNotFound
	}
	return price, err
}

func (s *Store) ReviseModelPrice(ctx context.Context, id string, price domain.ModelPrice) (domain.ModelPrice, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return domain.ModelPrice{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var original domain.ModelPrice
	err = tx.QueryRow(ctx, `SELECT `+modelPriceColumns+` FROM model_prices WHERE id=$1 FOR UPDATE`, id).
		Scan(modelPriceScanTargets(&original)...)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ModelPrice{}, ErrNotFound
	}
	if err != nil {
		return domain.ModelPrice{}, err
	}
	if !original.Active {
		return domain.ModelPrice{}, ErrPriceSuperseded
	}
	price.Model = original.Model
	price.PriceType = original.PriceType
	price.ImageSize = original.ImageSize
	price.ImageQuality = original.ImageQuality
	price.Active = true
	query := `UPDATE model_prices SET active=false WHERE model=$1 AND price_type=$2 AND active=true`
	args := []any{price.Model, price.PriceType}
	if price.PriceType == "image" {
		query += ` AND image_size=$3 AND image_quality=$4`
		args = append(args, price.ImageSize, price.ImageQuality)
	}
	if _, err := tx.Exec(ctx, query, args...); err != nil {
		return domain.ModelPrice{}, err
	}
	err = tx.QueryRow(ctx, `
		INSERT INTO model_prices(model,price_type,input_per_million_microusd,cached_input_per_million_microusd,
			output_per_million_microusd,long_context_threshold_tokens,long_context_input_per_million_microusd,
			long_context_cached_input_per_million_microusd,long_context_output_per_million_microusd,
			image_per_unit_microusd,image_size,image_quality,multiplier_ppm,active)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,true)
		RETURNING `+modelPriceColumns,
		price.Model, price.PriceType, price.InputPerMillionMicrousd, price.CachedInputPerMillionMicrousd,
		price.OutputPerMillionMicrousd, price.LongContextThresholdTokens,
		price.LongContextInputPerMillionMicrousd, price.LongContextCachedInputPerMillionMicrousd,
		price.LongContextOutputPerMillionMicrousd, price.ImagePerUnitMicrousd, price.ImageSize,
		price.ImageQuality, price.MultiplierPPM).Scan(modelPriceScanTargets(&price)...)
	if err != nil {
		return domain.ModelPrice{}, err
	}
	return price, tx.Commit(ctx)
}

const effectiveModelPriceColumns = `p.id,p.model,p.price_type,p.input_per_million_microusd,
	p.cached_input_per_million_microusd,p.output_per_million_microusd,p.long_context_threshold_tokens,
	p.long_context_input_per_million_microusd,p.long_context_cached_input_per_million_microusd,
	p.long_context_output_per_million_microusd,p.image_per_unit_microusd,
	p.image_size,p.image_quality,COALESCE(o.multiplier_ppm,p.multiplier_ppm),p.active,p.created_at`

// EffectiveModelPrice returns the active global text price with a matching
// per-user multiplier applied when one exists.
func (s *Store) EffectiveModelPrice(ctx context.Context, userID, model string) (domain.ModelPrice, error) {
	var price domain.ModelPrice
	err := s.pool.QueryRow(ctx, `SELECT `+effectiveModelPriceColumns+`
		FROM model_prices p
		LEFT JOIN user_price_overrides o
		  ON o.user_id=$1 AND o.model=p.model AND o.price_type=p.price_type
		 AND o.image_size=p.image_size AND o.image_quality=p.image_quality AND o.active=true
		WHERE p.price_type='text' AND p.active=true
		  AND (p.model=$2 OR ($2 LIKE p.model || '-____-__-__' AND length($2)=length(p.model)+11))
		ORDER BY (p.model=$2) DESC,length(p.model) DESC,p.created_at DESC LIMIT 1`, userID, model).
		Scan(modelPriceScanTargets(&price)...)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ModelPrice{}, ErrNotFound
	}
	if err == nil {
		err = s.applyOrganizationPrice(ctx, userID, &price)
	}
	return price, err
}

func (s *Store) ActiveImageModelPrice(ctx context.Context, model, size, quality string) (domain.ModelPrice, error) {
	var price domain.ModelPrice
	err := s.pool.QueryRow(ctx, `SELECT `+modelPriceColumns+`
		FROM model_prices
		WHERE model=$1 AND price_type='image' AND image_size=$2 AND image_quality=$3 AND active=true
		ORDER BY created_at DESC LIMIT 1`, model, size, quality).Scan(modelPriceScanTargets(&price)...)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ModelPrice{}, ErrNotFound
	}
	return price, err
}

// EffectiveImageModelPrice returns the active global image SKU price with a
// matching per-user multiplier applied when one exists.
func (s *Store) EffectiveImageModelPrice(ctx context.Context, userID, model, size, quality string) (domain.ModelPrice, error) {
	var price domain.ModelPrice
	err := s.pool.QueryRow(ctx, `SELECT `+effectiveModelPriceColumns+`
		FROM model_prices p
		LEFT JOIN user_price_overrides o
		  ON o.user_id=$1 AND o.model=p.model AND o.price_type=p.price_type
		 AND o.image_size=p.image_size AND o.image_quality=p.image_quality AND o.active=true
		WHERE p.price_type='image' AND p.image_size=$3 AND p.image_quality=$4 AND p.active=true
		  AND (p.model=$2 OR ($2 LIKE p.model || '-____-__-__' AND length($2)=length(p.model)+11))
		ORDER BY (p.model=$2) DESC,length(p.model) DESC,p.created_at DESC LIMIT 1`, userID, model, size, quality).
		Scan(modelPriceScanTargets(&price)...)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ModelPrice{}, ErrNotFound
	}
	if err == nil {
		err = s.applyOrganizationPrice(ctx, userID, &price)
	}
	return price, err
}

func (s *Store) ActiveModelPrices(ctx context.Context) ([]domain.ModelPrice, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+modelPriceColumns+`
		FROM model_prices WHERE active=true ORDER BY model,price_type,image_size,image_quality`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	prices := make([]domain.ModelPrice, 0)
	for rows.Next() {
		var price domain.ModelPrice
		if err := rows.Scan(modelPriceScanTargets(&price)...); err != nil {
			return nil, err
		}
		prices = append(prices, price)
	}
	return prices, rows.Err()
}

const userPriceOverrideColumns = `o.id,o.user_id,u.email,u.name,o.model,o.price_type,o.image_size,
	o.image_quality,o.multiplier_ppm,o.active,o.created_at`

func userPriceOverrideScanTargets(item *domain.UserPriceOverride) []any {
	return []any{&item.ID, &item.UserID, &item.UserEmail, &item.UserName, &item.Model,
		&item.PriceType, &item.ImageSize, &item.ImageQuality, &item.MultiplierPPM,
		&item.Active, &item.CreatedAt}
}

func (s *Store) ActiveUserPriceOverrides(ctx context.Context) ([]domain.UserPriceOverride, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+userPriceOverrideColumns+`
		FROM user_price_overrides o
		JOIN users u ON u.id=o.user_id
		WHERE o.active=true
		ORDER BY u.email,o.model,o.price_type,o.image_size,o.image_quality`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]domain.UserPriceOverride, 0)
	for rows.Next() {
		var item domain.UserPriceOverride
		if err := rows.Scan(userPriceOverrideScanTargets(&item)...); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Store) CreateUserPriceOverride(ctx context.Context, item domain.UserPriceOverride, createdBy string) (domain.UserPriceOverride, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return domain.UserPriceOverride{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var userEmail, userName string
	var corporate bool
	if err := tx.QueryRow(ctx, `SELECT email,name,organization_id IS NOT NULL FROM users WHERE id=$1 FOR UPDATE`, item.UserID).
		Scan(&userEmail, &userName, &corporate); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.UserPriceOverride{}, ErrNotFound
		}
		return domain.UserPriceOverride{}, err
	}
	if corporate {
		return domain.UserPriceOverride{}, ErrOrganizationDenied
	}
	if _, err := tx.Exec(ctx, `
		UPDATE user_price_overrides SET active=false
		WHERE user_id=$1 AND model=$2 AND price_type=$3 AND image_size=$4 AND image_quality=$5 AND active=true`,
		item.UserID, item.Model, item.PriceType, item.ImageSize, item.ImageQuality); err != nil {
		return domain.UserPriceOverride{}, err
	}
	item.UserEmail = userEmail
	item.UserName = userName
	err = tx.QueryRow(ctx, `
		INSERT INTO user_price_overrides(user_id,model,price_type,image_size,image_quality,multiplier_ppm,active,created_by)
		VALUES($1,$2,$3,$4,$5,$6,true,$7)
		RETURNING id,active,created_at`, item.UserID, item.Model, item.PriceType,
		item.ImageSize, item.ImageQuality, item.MultiplierPPM, createdBy).
		Scan(&item.ID, &item.Active, &item.CreatedAt)
	if err != nil {
		return domain.UserPriceOverride{}, err
	}
	return item, tx.Commit(ctx)
}

func (s *Store) DisableUserPriceOverride(ctx context.Context, id string) (domain.UserPriceOverride, error) {
	var item domain.UserPriceOverride
	err := s.pool.QueryRow(ctx, `
		UPDATE user_price_overrides o SET active=false
		FROM users u
		WHERE o.id=$1 AND o.active=true AND u.id=o.user_id
		RETURNING `+userPriceOverrideColumns, id).Scan(userPriceOverrideScanTargets(&item)...)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.UserPriceOverride{}, ErrNotFound
	}
	return item, err
}

func (s *Store) CreateInvitation(ctx context.Context, digest, ciphertext, note string, maxUses int, expiresAt *time.Time, createdBy string) (string, error) {
	var id string
	err := s.pool.QueryRow(ctx, `
		INSERT INTO invitations(code_digest,code_ciphertext,note,max_uses,expires_at,created_by)
		VALUES($1,$2,$3,$4,$5,$6)
		RETURNING id`, digest, ciphertext, note, maxUses, expiresAt, createdBy).Scan(&id)
	return id, err
}

func (s *Store) ListInvitations(ctx context.Context) ([]Invitation, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT i.id,COALESCE(i.code_ciphertext,''),i.note,i.max_uses,i.used_count,i.expires_at,
		       COALESCE(u.email,'system'),i.created_at
		FROM invitations i
		LEFT JOIN users u ON u.id=i.created_by
		WHERE i.referrer_user_id IS NULL
		ORDER BY i.created_at DESC
		LIMIT 500`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	invitations := make([]Invitation, 0)
	for rows.Next() {
		var invitation Invitation
		if err := rows.Scan(&invitation.ID, &invitation.CodeCiphertext, &invitation.Note, &invitation.MaxUses, &invitation.UsedCount, &invitation.ExpiresAt, &invitation.CreatedByEmail, &invitation.CreatedAt); err != nil {
			return nil, err
		}
		invitations = append(invitations, invitation)
	}
	return invitations, rows.Err()
}

func (s *Store) ListUsers(ctx context.Context) ([]domain.User, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT u.id,u.email,u.name,u.note,u.role,u.status,w.balance_microusd,u.created_at,COALESCE(u.organization_id::text,'')
		FROM users u JOIN wallet_accounts w ON w.user_id=u.id ORDER BY u.created_at DESC LIMIT 500`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	users := make([]domain.User, 0)
	for rows.Next() {
		var user domain.User
		if err := rows.Scan(&user.ID, &user.Email, &user.Name, &user.Note, &user.Role, &user.Status, &user.BalanceMicrousd, &user.CreatedAt, &user.OrganizationID); err != nil {
			return nil, err
		}
		users = append(users, user)
	}
	return users, rows.Err()
}

func (s *Store) UpdateUserNote(ctx context.Context, userID, note string) error {
	if !validUUID(userID) {
		return ErrNotFound
	}
	result, err := s.pool.Exec(ctx, `UPDATE users SET note=$2,updated_at=now() WHERE id=$1`, userID, note)
	if err == nil && result.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

func (s *Store) UpdateUserStatus(ctx context.Context, userID, status string) error {
	if !validUUID(userID) || (status != "active" && status != "disabled") {
		return ErrNotFound
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var role, currentStatus string
	if err := tx.QueryRow(ctx, `SELECT role,status FROM users WHERE id=$1 FOR UPDATE`, userID).Scan(&role, &currentStatus); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	if role == "admin" {
		return ErrAdminStatusProtected
	}
	if currentStatus == status {
		return tx.Commit(ctx)
	}
	if _, err := tx.Exec(ctx, `UPDATE users SET status=$2,updated_at=now() WHERE id=$1`, userID, status); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	return nil
}

// ResetUserPassword updates the password, revokes every existing login session,
// and records the action in one transaction. The password hash is deliberately
// excluded from the audit metadata.
func (s *Store) ResetUserPassword(ctx context.Context, actorID, userID, passwordHash string) (int64, error) {
	if !validUUID(userID) {
		return 0, ErrNotFound
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	updated, err := tx.Exec(ctx, `UPDATE users SET password_hash=$2,must_change_password=(organization_id IS NOT NULL),updated_at=now() WHERE id=$1`, userID, passwordHash)
	if err != nil {
		return 0, err
	}
	if updated.RowsAffected() == 0 {
		return 0, ErrNotFound
	}
	revoked, err := tx.Exec(ctx, `DELETE FROM sessions WHERE user_id=$1`, userID)
	if err != nil {
		return 0, err
	}
	revokedSessions := revoked.RowsAffected()
	if _, err := tx.Exec(ctx, `
		INSERT INTO audit_logs(actor_user_id,action,target_type,target_id,metadata)
		VALUES($1,'user.password_reset','user',$2,jsonb_build_object('sessions_revoked',$3::bigint))`,
		actorID, userID, revokedSessions); err != nil {
		return 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return revokedSessions, nil
}

func (s *Store) Audit(ctx context.Context, actorID, action, targetType, targetID string, metadata any) error {
	body, err := json.Marshal(metadata)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `INSERT INTO audit_logs(actor_user_id,action,target_type,target_id,metadata) VALUES($1,$2,$3,$4,$5)`, actorID, action, targetType, targetID, body)
	return err
}

func (s *Store) ListAuditLogs(ctx context.Context, filter AuditHistoryFilter) ([]AuditLog, CursorPage, error) {
	if err := validateHistoryFilter(filter.HistoryFilter); err != nil {
		return nil, CursorPage{}, err
	}
	if len(filter.Action) > 120 || len(filter.TargetType) > 120 {
		return nil, CursorPage{}, ErrInvalidFilter
	}
	cursor, err := decodeHistoryCursor(filter.Cursor)
	if err != nil {
		return nil, CursorPage{}, err
	}
	conditions := []string{"TRUE"}
	args := make([]any, 0, 7)
	addCondition := func(column, operator string, value any) {
		args = append(args, value)
		conditions = append(conditions, fmt.Sprintf("%s %s $%d", column, operator, len(args)))
	}
	if filter.UserID != "" {
		addCondition("a.actor_user_id", "=", filter.UserID)
	}
	if filter.Action != "" {
		addCondition("a.action", "=", filter.Action)
	}
	if filter.TargetType != "" {
		addCondition("a.target_type", "=", filter.TargetType)
	}
	if filter.From != nil {
		addCondition("a.created_at", ">=", *filter.From)
	}
	if filter.To != nil {
		addCondition("a.created_at", "<=", *filter.To)
	}
	if !cursor.CreatedAt.IsZero() {
		args = append(args, cursor.CreatedAt, cursor.ID)
		conditions = append(conditions, fmt.Sprintf("(a.created_at,a.id) < ($%d,$%d)", len(args)-1, len(args)))
	}
	pageSize := normalizePageSize(filter.Limit)
	args = append(args, pageSize+1)
	rows, err := s.pool.Query(ctx, `
		SELECT a.id,COALESCE(a.actor_user_id::text,''),COALESCE(u.email,'system'),COALESCE(u.name,'系统'),
		       a.action,a.target_type,a.target_id,a.metadata,a.created_at
		FROM audit_logs a
		LEFT JOIN users u ON u.id=a.actor_user_id
		WHERE `+strings.Join(conditions, " AND ")+`
		ORDER BY a.created_at DESC,a.id DESC
		LIMIT $`+fmt.Sprint(len(args)), args...)
	if err != nil {
		return nil, CursorPage{}, err
	}
	defer rows.Close()
	logs := make([]AuditLog, 0, pageSize+1)
	for rows.Next() {
		var log AuditLog
		if err := rows.Scan(&log.ID, &log.ActorUserID, &log.ActorEmail, &log.ActorName, &log.Action,
			&log.TargetType, &log.TargetID, &log.Metadata, &log.CreatedAt); err != nil {
			return nil, CursorPage{}, err
		}
		logs = append(logs, log)
	}
	if err := rows.Err(); err != nil {
		return nil, CursorPage{}, err
	}
	page := CursorPage{PageSize: pageSize, HasMore: len(logs) > pageSize}
	if page.HasMore {
		logs = logs[:pageSize]
		last := logs[len(logs)-1]
		page.NextCursor = encodeHistoryCursor(last.CreatedAt, last.ID)
	}
	return logs, page, nil
}
