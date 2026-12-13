package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"relay/internal/domain"
	"relay/internal/imagespec"
)

const (
	SingleUseImageModel    = imagespec.Model
	SingleUseImageSize     = imagespec.DefaultSize
	SingleUseImageQuality  = imagespec.DefaultQuality
	SingleUseImageCount    = imagespec.DefaultCount
	SingleUseImageOutput   = imagespec.DefaultFormat
	SingleUseImageRPMLimit = 10
	SingleUseImageEndpoint = "/v1/images/generations"
)

type SingleUseImageSpec struct {
	Model           string
	ImageSize       string
	Quality         string
	ImageCount      int
	OutputFormat    string
	MaxCostMicrousd int64
}

func (s *Store) CreateSingleUseImageKey(ctx context.Context, userID, orderReference string, material APIKeyMaterial, expiresAt time.Time, spec SingleUseImageSpec) (domain.SingleUseImageKey, error) {
	var corporate bool
	if err := s.pool.QueryRow(ctx, `SELECT organization_id IS NOT NULL FROM users WHERE id=$1`, userID).Scan(&corporate); err != nil {
		return domain.SingleUseImageKey{}, err
	}
	if corporate {
		return domain.SingleUseImageKey{}, ErrOrganizationDenied
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return domain.SingleUseImageKey{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	name := "图片订单 · " + orderReference
	var item domain.SingleUseImageKey
	err = tx.QueryRow(ctx, `
		INSERT INTO api_keys(user_id,name,key_digest,key_prefix,key_suffix,key_ciphertext,rpm_limit,model_allowlist,expires_at)
		VALUES($1,$2,$3,$4,$5,$6,$7,ARRAY[$8]::text[],$9)
		RETURNING id,name,key_prefix,key_suffix,status,expires_at,created_at`,
		userID, name, material.Digest, material.Prefix, material.Suffix, material.Ciphertext,
		SingleUseImageRPMLimit, spec.Model, expiresAt).
		Scan(&item.ID, &item.Name, &item.Prefix, &item.Suffix, &item.KeyStatus, &item.ExpiresAt, &item.CreatedAt)
	if err != nil {
		return domain.SingleUseImageKey{}, err
	}
	err = tx.QueryRow(ctx, `
		INSERT INTO single_use_image_keys(api_key_id,order_reference,model,image_size,quality,image_count,output_format,max_cost_microusd)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8)
		RETURNING state,order_reference,model,image_size,quality,image_count,output_format,max_cost_microusd`,
		item.ID, orderReference, spec.Model, spec.ImageSize, spec.Quality,
		spec.ImageCount, spec.OutputFormat, spec.MaxCostMicrousd).
		Scan(&item.State, &item.OrderReference, &item.Model, &item.ImageSize, &item.Quality,
			&item.ImageCount, &item.OutputFormat, &item.MaxCostMicrousd)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return domain.SingleUseImageKey{}, ErrDuplicateOrderReference
		}
		return domain.SingleUseImageKey{}, err
	}
	item.SecretAvailable = true
	if err := tx.Commit(ctx); err != nil {
		return domain.SingleUseImageKey{}, err
	}
	return item, nil
}

func (s *Store) SingleUseImagePolicyByID(ctx context.Context, userID, keyID string) (SingleUseImagePolicy, error) {
	var policy SingleUseImagePolicy
	err := s.pool.QueryRow(ctx, `
		SELECT s.state,s.model,s.image_size,s.quality,s.image_count,s.output_format,s.max_cost_microusd
		FROM single_use_image_keys s
		JOIN api_keys k ON k.id=s.api_key_id
		WHERE s.api_key_id=$1 AND k.user_id=$2`, keyID, userID).
		Scan(&policy.State, &policy.Model, &policy.ImageSize, &policy.Quality,
			&policy.ImageCount, &policy.OutputFormat, &policy.MaxCostMicrousd)
	if errors.Is(err, pgx.ErrNoRows) {
		return SingleUseImagePolicy{}, ErrNotFound
	}
	return policy, err
}

func (s *Store) ListSingleUseImageKeys(ctx context.Context, userID string) ([]domain.SingleUseImageKey, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT k.id,k.name,k.key_prefix,k.key_suffix,k.status,s.state,s.order_reference,s.model,
		       s.image_size,s.quality,s.image_count,s.output_format,s.max_cost_microusd,s.request_id,
		       r.status,r.error_code,COALESCE(r.cost_microusd,0),k.expires_at,s.consumed_at,k.created_at,
		       k.key_ciphertext IS NOT NULL AND k.key_ciphertext <> ''
		FROM single_use_image_keys s
		JOIN api_keys k ON k.id=s.api_key_id
		LEFT JOIN requests r ON r.id=s.request_id
		WHERE k.user_id=$1
		ORDER BY k.created_at DESC
		LIMIT 500`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]domain.SingleUseImageKey, 0)
	for rows.Next() {
		var item domain.SingleUseImageKey
		if err := rows.Scan(&item.ID, &item.Name, &item.Prefix, &item.Suffix, &item.KeyStatus, &item.State,
			&item.OrderReference, &item.Model, &item.ImageSize, &item.Quality, &item.ImageCount,
			&item.OutputFormat, &item.MaxCostMicrousd, &item.RequestID, &item.RequestStatus,
			&item.ErrorCode, &item.CostMicrousd, &item.ExpiresAt, &item.ConsumedAt, &item.CreatedAt,
			&item.SecretAvailable); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Store) RevokeSingleUseImageKey(ctx context.Context, userID, keyID string) error {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var state string
	if err := tx.QueryRow(ctx, `
		SELECT s.state
		FROM single_use_image_keys s JOIN api_keys k ON k.id=s.api_key_id
		WHERE s.api_key_id=$1 AND k.user_id=$2
		FOR UPDATE OF s,k`, keyID, userID).Scan(&state); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	switch state {
	case "processing", "reconcile":
		return ErrKeyBusy
	case "consumed", "revoked":
		return ErrKeyConsumed
	}
	if _, err := tx.Exec(ctx, `UPDATE single_use_image_keys SET state='revoked',updated_at=now() WHERE api_key_id=$1`, keyID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE api_keys SET status='revoked',revoked_at=now() WHERE id=$1`, keyID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) ReserveSingleUseImageRequest(ctx context.Context, key GatewayKey, endpoint string) (Reservation, error) {
	if endpoint != SingleUseImageEndpoint && endpoint != "/v1/images/edits" {
		return Reservation{}, fmt.Errorf("single-use image endpoint %q is not allowed", endpoint)
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return Reservation{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var state, status, model string
	var expiresAt *time.Time
	var maxCost int64
	if err := tx.QueryRow(ctx, `
		SELECT s.state,k.status,k.expires_at,s.model,s.max_cost_microusd
		FROM single_use_image_keys s JOIN api_keys k ON k.id=s.api_key_id
		WHERE s.api_key_id=$1 AND k.user_id=$2
		FOR UPDATE OF s,k`, key.ID, key.UserID).
		Scan(&state, &status, &expiresAt, &model, &maxCost); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Reservation{}, ErrNotFound
		}
		return Reservation{}, err
	}
	if status != "active" || (expiresAt != nil && !expiresAt.After(time.Now())) {
		return Reservation{}, ErrKeyConsumed
	}
	switch state {
	case "processing":
		return Reservation{}, ErrKeyBusy
	case "reconcile":
		return Reservation{}, ErrKeyNeedsReconcile
	case "consumed", "revoked":
		return Reservation{}, ErrKeyConsumed
	case "unused":
	default:
		return Reservation{}, fmt.Errorf("invalid single-use image key state %q", state)
	}
	var requestID string
	if err := tx.QueryRow(ctx, `
		INSERT INTO requests(user_id,api_key_id,model,endpoint,status,reserved_microusd,billing_source)
		VALUES($1,$2,$3,$4,'reserved',$5,'pending')
		RETURNING id`, key.UserID, key.ID, model, endpoint, maxCost).Scan(&requestID); err != nil {
		return Reservation{}, err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE single_use_image_keys
		SET state='processing',request_id=$2,updated_at=now()
		WHERE api_key_id=$1`, key.ID, requestID); err != nil {
		return Reservation{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Reservation{}, err
	}
	return Reservation{RequestID: requestID}, nil
}

func (s *Store) ResolveSingleUseImageKey(ctx context.Context, userID, keyID, action string, usage domain.Usage, cost int64) error {
	if action != "retry" && action != "consume" {
		return errors.New("invalid reconciliation action")
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var requestID *string
	if err := tx.QueryRow(ctx, `
		SELECT s.request_id
		FROM single_use_image_keys s JOIN api_keys k ON k.id=s.api_key_id
		WHERE s.api_key_id=$1 AND k.user_id=$2`, keyID, userID).Scan(&requestID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	if requestID == nil {
		return ErrKeyNeedsReconcile
	}
	var requestStatus string
	var reserved int64
	if err := tx.QueryRow(ctx, `SELECT status,reserved_microusd FROM requests WHERE id=$1 FOR UPDATE`, *requestID).Scan(&requestStatus, &reserved); err != nil {
		return err
	}
	var state string
	var imageCount int64
	if err := tx.QueryRow(ctx, `
		SELECT s.state,s.image_count
		FROM single_use_image_keys s JOIN api_keys k ON k.id=s.api_key_id
		WHERE s.api_key_id=$1 AND k.user_id=$2 AND s.request_id=$3
		FOR UPDATE OF s,k`, keyID, userID, *requestID).Scan(&state, &imageCount); err != nil {
		return err
	}
	if state != "reconcile" {
		return ErrKeyNeedsReconcile
	}
	if requestStatus != "reconcile" {
		return ErrKeyNeedsReconcile
	}

	if action == "retry" {
		if _, err := tx.Exec(ctx, `
			UPDATE requests SET status='failed',billing_source='no_charge',error_code='manual_retry',finished_at=now() WHERE id=$1`, *requestID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			UPDATE single_use_image_keys SET state='unused',request_id=NULL,updated_at=now() WHERE api_key_id=$1`, keyID); err != nil {
			return err
		}
	} else {
		if cost < 0 || cost > reserved {
			return ErrCostLimitExceeded
		}
		if _, err := tx.Exec(ctx, `
			UPDATE requests SET status='completed',input_tokens=$2,cached_input_tokens=$3,output_tokens=$4,
			cost_microusd=$5,text_cost_microusd=0,image_cost_microusd=$5,image_count=$6,
			billing_source='manual',error_code='manual_confirmed',finished_at=now()
			WHERE id=$1`, *requestID, usage.InputTokens, usage.CachedInputTokens, usage.OutputTokens, cost, imageCount); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			UPDATE single_use_image_keys SET state='consumed',consumed_at=now(),updated_at=now() WHERE api_key_id=$1`, keyID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE api_keys SET status='revoked',revoked_at=now() WHERE id=$1`, keyID); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}
