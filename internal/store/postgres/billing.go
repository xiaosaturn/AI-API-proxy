package postgres

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"relay/internal/domain"
)

type Reservation struct {
	RequestID string
	Balance   int64
}

// EnsureReservationAmount tops up a regular user's reservation atomically
// when final usage is higher than the initial estimate.
func (s *Store) EnsureReservationAmount(ctx context.Context, requestID string, target int64) error {
	if target <= 0 {
		return errors.New("reservation target must be positive")
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return err
	}
	defer rollbackAccounting(tx)
	var userID, orgID, status string
	var reserved int64
	if err := tx.QueryRow(ctx, `SELECT r.user_id,COALESCE(u.organization_id::text,''),r.status,r.reserved_microusd FROM requests r JOIN users u ON u.id=r.user_id WHERE r.id=$1 FOR UPDATE`, requestID).Scan(&userID, &orgID, &status, &reserved); err != nil {
		return err
	}
	if status != "reserved" && status != "reconcile" || target <= reserved || orgID != "" {
		return tx.Commit(ctx)
	}
	delta := target - reserved
	var balance int64
	if err := tx.QueryRow(ctx, `SELECT balance_microusd FROM wallet_accounts WHERE user_id=$1 FOR UPDATE`, userID).Scan(&balance); err != nil {
		return err
	}
	if balance < delta {
		return ErrInsufficientBalance
	}
	balance -= delta
	if _, err := tx.Exec(ctx, `UPDATE wallet_accounts SET balance_microusd=$2,updated_at=now() WHERE user_id=$1`, userID, balance); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE requests SET reserved_microusd=$2 WHERE id=$1`, requestID, target); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO ledger_entries(user_id,request_id,kind,amount_microusd,balance_after_microusd,note) VALUES($1,$2,'reserve',$3,$4,'additional reservation')`, userID, requestID, -delta, balance); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) ReserveRequest(ctx context.Context, userID, apiKeyID, model, endpoint string, amount int64) (Reservation, error) {
	if amount <= 0 {
		return Reservation{}, errors.New("reservation amount must be positive")
	}
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		reservation, err := s.reserveRequestOnce(ctx, userID, apiKeyID, model, endpoint, amount)
		if err == nil || !isRetryableTransactionError(err) {
			return reservation, err
		}
		lastErr = err
		if attempt < 2 {
			delay := time.Duration(10+attempt*15) * time.Millisecond
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return Reservation{}, ctx.Err()
			case <-timer.C:
			}
		}
	}
	return Reservation{}, lastErr
}

func (s *Store) reserveRequestOnce(ctx context.Context, userID, apiKeyID, model, endpoint string, amount int64) (Reservation, error) {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return Reservation{}, err
	}
	defer rollbackAccounting(tx)
	var orgID string
	if err := tx.QueryRow(ctx, `SELECT COALESCE(organization_id::text,'') FROM api_keys WHERE id=$1 AND user_id=$2`, apiKeyID, userID).Scan(&orgID); err != nil {
		return Reservation{}, err
	}
	if orgID != "" {
		return reserveOrganizationRequest(ctx, tx, orgID, userID, apiKeyID, model, endpoint, amount)
	}

	var balance int64
	if err := tx.QueryRow(ctx, `SELECT balance_microusd FROM wallet_accounts WHERE user_id=$1 FOR UPDATE`, userID).Scan(&balance); err != nil {
		return Reservation{}, err
	}
	if balance < amount {
		return Reservation{}, ErrInsufficientBalance
	}
	balance -= amount
	var requestID string
	if err := tx.QueryRow(ctx, `
		INSERT INTO requests(user_id,api_key_id,model,endpoint,status,reserved_microusd,billing_source)
		VALUES($1,$2,$3,$4,'reserved',$5,'pending') RETURNING id`, userID, apiKeyID, model, endpoint, amount).Scan(&requestID); err != nil {
		return Reservation{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE wallet_accounts SET balance_microusd=$2,updated_at=now() WHERE user_id=$1`, userID, balance); err != nil {
		return Reservation{}, err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO ledger_entries(user_id,request_id,kind,amount_microusd,balance_after_microusd,note)
		VALUES($1,$2,'reserve',$3,$4,'request reservation')`, userID, requestID, -amount, balance); err != nil {
		return Reservation{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Reservation{}, err
	}
	return Reservation{RequestID: requestID, Balance: balance}, nil
}

func isRetryableTransactionError(err error) bool {
	var postgresError *pgconn.PgError
	if !errors.As(err, &postgresError) {
		return false
	}
	return postgresError.Code == "40001" || postgresError.Code == "40P01"
}

func (s *Store) SetRequestChannel(ctx context.Context, requestID, channelID string) error {
	result, err := s.pool.Exec(ctx, `
		UPDATE requests SET upstream_channel_id=$2
		WHERE id=$1 AND status='reserved'`, requestID, channelID)
	if err == nil && result.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

func settlementTotal(settlement domain.RequestSettlement) (int64, error) {
	if settlement.Usage.InputTokens < 0 || settlement.Usage.CachedInputTokens < 0 || settlement.Usage.OutputTokens < 0 ||
		settlement.TextCostMicrousd < 0 || settlement.ImageCostMicrousd < 0 || settlement.ImageCount < 0 {
		return 0, errors.New("request settlement values cannot be negative")
	}
	if settlement.TextCostMicrousd > math.MaxInt64-settlement.ImageCostMicrousd {
		return 0, errors.New("request settlement cost overflows int64")
	}
	switch settlement.BillingSource {
	case "token_usage", "token_and_image", "image_only", "fixed_image", "image_token_usage", "image_token_estimate", "manual":
	default:
		return 0, errors.New("request settlement billing source is invalid")
	}
	return settlement.TextCostMicrousd + settlement.ImageCostMicrousd, nil
}

func (s *Store) FinalizeRequest(ctx context.Context, requestID string, settlement domain.RequestSettlement, latencyMS int64, upstreamRequestID string) error {
	return retryAccountingTransaction(ctx, func() error {
		return s.finalizeRequestOnce(ctx, requestID, settlement, latencyMS, upstreamRequestID)
	})
}

func (s *Store) finalizeRequestOnce(ctx context.Context, requestID string, settlement domain.RequestSettlement, latencyMS int64, upstreamRequestID string) error {
	cost, err := settlementTotal(settlement)
	if err != nil {
		return err
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return err
	}
	defer rollbackAccounting(tx)
	var userID string
	var apiKeyID string
	var reserved int64
	var status string
	if err := tx.QueryRow(ctx, `SELECT user_id,api_key_id,reserved_microusd,status FROM requests WHERE id=$1 FOR UPDATE`, requestID).Scan(&userID, &apiKeyID, &reserved, &status); err != nil {
		return err
	}
	if status != "reserved" && status != "reconcile" {
		return nil
	}
	var orgID string
	if err := tx.QueryRow(ctx, `SELECT COALESCE(organization_id::text,'') FROM requests WHERE id=$1`, requestID).Scan(&orgID); err != nil {
		return err
	}
	if orgID != "" {
		return finalizeOrganizationRequest(ctx, tx, orgID, userID, requestID, reserved, cost, settlement, latencyMS, upstreamRequestID)
	}
	var singleState, singleRequestID string
	singleErr := tx.QueryRow(ctx, `
		SELECT state,request_id
		FROM single_use_image_keys
		WHERE api_key_id=$1
		FOR UPDATE`, apiKeyID).Scan(&singleState, &singleRequestID)
	if singleErr == nil {
		if singleRequestID != requestID || (singleState != "processing" && singleState != "reconcile") {
			return ErrKeyNeedsReconcile
		}
		if cost > reserved {
			return ErrCostLimitExceeded
		}
		if _, err := tx.Exec(ctx, `
			UPDATE requests SET status='completed',input_tokens=$2,cached_input_tokens=$3,output_tokens=$4,
			cost_microusd=$5,text_cost_microusd=$6,image_cost_microusd=$7,image_count=$8,billing_source=$9,
			latency_ms=$10,upstream_request_id=$11,error_code='',finished_at=now()
			WHERE id=$1`, requestID, settlement.Usage.InputTokens, settlement.Usage.CachedInputTokens,
			settlement.Usage.OutputTokens, cost, settlement.TextCostMicrousd, settlement.ImageCostMicrousd,
			settlement.ImageCount, settlement.BillingSource, latencyMS, upstreamRequestID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			UPDATE single_use_image_keys
			SET state='consumed',consumed_at=now(),updated_at=now()
			WHERE api_key_id=$1`, apiKeyID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE api_keys SET status='revoked',revoked_at=now() WHERE id=$1`, apiKeyID); err != nil {
			return err
		}
		return tx.Commit(ctx)
	}
	if !errors.Is(singleErr, pgx.ErrNoRows) {
		return singleErr
	}
	var balance int64
	if err := tx.QueryRow(ctx, `SELECT balance_microusd FROM wallet_accounts WHERE user_id=$1 FOR UPDATE`, userID).Scan(&balance); err != nil {
		return err
	}
	delta := reserved - cost
	if delta < 0 && balance < -delta {
		return ErrInsufficientBalance
	}
	if _, err := tx.Exec(ctx, `SELECT referral_consume_funding($1,$2,$3)`, userID, requestID, cost); err != nil {
		return err
	}
	balance += delta
	if _, err := tx.Exec(ctx, `UPDATE wallet_accounts SET balance_microusd=$2,updated_at=now() WHERE user_id=$1`, userID, balance); err != nil {
		return err
	}
	if delta != 0 {
		kind := "refund"
		note := "unused reservation returned"
		if delta < 0 {
			kind = "settle_adjustment"
			note = "actual usage exceeded reservation"
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO ledger_entries(user_id,request_id,kind,amount_microusd,balance_after_microusd,note)
			VALUES($1,$2,$3,$4,$5,$6)`, userID, requestID, kind, delta, balance, note); err != nil {
			return err
		}
	}
	_, err = tx.Exec(ctx, `
		UPDATE requests SET status='completed',input_tokens=$2,cached_input_tokens=$3,output_tokens=$4,
		cost_microusd=$5,text_cost_microusd=$6,image_cost_microusd=$7,image_count=$8,billing_source=$9,
		latency_ms=$10,upstream_request_id=$11,finished_at=now()
		WHERE id=$1`, requestID, settlement.Usage.InputTokens, settlement.Usage.CachedInputTokens,
		settlement.Usage.OutputTokens, cost, settlement.TextCostMicrousd, settlement.ImageCostMicrousd,
		settlement.ImageCount, settlement.BillingSource, latencyMS, upstreamRequestID)
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) FailRequest(ctx context.Context, requestID, errorCode string, latencyMS int64, uncertain bool) error {
	return retryAccountingTransaction(ctx, func() error {
		return s.failRequestOnce(ctx, requestID, errorCode, latencyMS, uncertain)
	})
}

func (s *Store) failRequestOnce(ctx context.Context, requestID, errorCode string, latencyMS int64, uncertain bool) error {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return err
	}
	defer rollbackAccounting(tx)
	var userID string
	var apiKeyID string
	var reserved int64
	var status string
	if err := tx.QueryRow(ctx, `SELECT user_id,api_key_id,reserved_microusd,status FROM requests WHERE id=$1 FOR UPDATE`, requestID).Scan(&userID, &apiKeyID, &reserved, &status); err != nil {
		return err
	}
	if status != "reserved" {
		return nil
	}
	var orgID string
	if err := tx.QueryRow(ctx, `SELECT COALESCE(organization_id::text,'') FROM requests WHERE id=$1`, requestID).Scan(&orgID); err != nil {
		return err
	}
	if orgID != "" {
		return failOrganizationRequest(ctx, tx, orgID, userID, requestID, reserved, errorCode, latencyMS, uncertain)
	}
	var singleState, singleRequestID string
	singleErr := tx.QueryRow(ctx, `
		SELECT state,request_id
		FROM single_use_image_keys
		WHERE api_key_id=$1
		FOR UPDATE`, apiKeyID).Scan(&singleState, &singleRequestID)
	if singleErr == nil {
		if singleRequestID != requestID || singleState != "processing" {
			return ErrKeyNeedsReconcile
		}
		if uncertain {
			if _, err := tx.Exec(ctx, `UPDATE requests SET status='reconcile',error_code=$2,latency_ms=$3,finished_at=now() WHERE id=$1`, requestID, errorCode, latencyMS); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE single_use_image_keys SET state='reconcile',updated_at=now() WHERE api_key_id=$1`, apiKeyID); err != nil {
				return err
			}
		} else {
			if _, err := tx.Exec(ctx, `UPDATE requests SET status='failed',billing_source='no_charge',error_code=$2,latency_ms=$3,finished_at=now() WHERE id=$1`, requestID, errorCode, latencyMS); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE single_use_image_keys SET state='unused',request_id=NULL,updated_at=now() WHERE api_key_id=$1`, apiKeyID); err != nil {
				return err
			}
		}
		return tx.Commit(ctx)
	}
	if !errors.Is(singleErr, pgx.ErrNoRows) {
		return singleErr
	}
	if uncertain {
		_, err = tx.Exec(ctx, `UPDATE requests SET status='reconcile',error_code=$2,latency_ms=$3,finished_at=now() WHERE id=$1`, requestID, errorCode, latencyMS)
		if err != nil {
			return err
		}
		return tx.Commit(ctx)
	}
	var balance int64
	if err := tx.QueryRow(ctx, `SELECT balance_microusd FROM wallet_accounts WHERE user_id=$1 FOR UPDATE`, userID).Scan(&balance); err != nil {
		return err
	}
	balance += reserved
	if _, err := tx.Exec(ctx, `UPDATE wallet_accounts SET balance_microusd=$2,updated_at=now() WHERE user_id=$1`, userID, balance); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO ledger_entries(user_id,request_id,kind,amount_microusd,balance_after_microusd,note)
		VALUES($1,$2,'refund',$3,$4,'failed request reservation returned')`, userID, requestID, reserved, balance); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE requests SET status='failed',billing_source='no_charge',error_code=$2,latency_ms=$3,finished_at=now() WHERE id=$1`, requestID, errorCode, latencyMS)
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) CreditUser(ctx context.Context, actorID, userID string, amount int64, note string) (int64, error) {
	if amount == 0 {
		return 0, errors.New("credit amount cannot be zero")
	}
	var corporate bool
	if err := s.pool.QueryRow(ctx, `SELECT organization_id IS NOT NULL FROM users WHERE id=$1`, userID).Scan(&corporate); err != nil {
		return 0, err
	}
	if corporate {
		return 0, ErrOrganizationDenied
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return 0, err
	}
	defer rollbackAccounting(tx)
	var balance int64
	if err := tx.QueryRow(ctx, `SELECT balance_microusd FROM wallet_accounts WHERE user_id=$1 FOR UPDATE`, userID).Scan(&balance); err != nil {
		return 0, err
	}
	if amount < 0 && balance+amount < 0 {
		return 0, ErrInsufficientBalance
	}
	if amount > 0 && balance > math.MaxInt64-amount {
		return 0, errors.New("wallet balance overflow")
	}
	if _, err := tx.Exec(ctx, `SELECT referral_ensure_funding($1)`, userID); err != nil {
		return 0, err
	}
	if amount > 0 {
		if _, err := tx.Exec(ctx, `INSERT INTO wallet_funding_lots(user_id,source,original_microusd,remaining_microusd) VALUES($1,'adjustment',$2,$2)`, userID, amount); err != nil {
			return 0, err
		}
	} else if _, err := tx.Exec(ctx, `SELECT referral_consume_funding($1,NULL,$2)`, userID, -amount); err != nil {
		return 0, err
	}
	balance += amount
	if _, err := tx.Exec(ctx, `UPDATE wallet_accounts SET balance_microusd=$2,updated_at=now() WHERE user_id=$1`, userID, balance); err != nil {
		return 0, err
	}
	kind := "credit"
	if amount < 0 {
		kind = "debit"
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO ledger_entries(user_id,kind,amount_microusd,balance_after_microusd,note,created_by)
		VALUES($1,$2,$3,$4,$5,$6)`, userID, kind, amount, balance, note, actorID); err != nil {
		return 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return balance, nil
}

func (s *Store) ListWalletAdjustments(ctx context.Context, filter HistoryFilter) ([]domain.WalletAdjustment, CursorPage, error) {
	if err := validateHistoryFilter(filter); err != nil {
		return nil, CursorPage{}, err
	}
	cursor, err := decodeHistoryCursor(filter.Cursor)
	if err != nil {
		return nil, CursorPage{}, err
	}
	conditions := []string{"l.kind IN ('credit','debit')"}
	args := make([]any, 0, 6)
	addCondition := func(column, operator string, value any) {
		args = append(args, value)
		conditions = append(conditions, fmt.Sprintf("%s %s $%d", column, operator, len(args)))
	}
	if filter.UserID != "" {
		addCondition("l.user_id", "=", filter.UserID)
	}
	if filter.From != nil {
		addCondition("l.created_at", ">=", *filter.From)
	}
	if filter.To != nil {
		addCondition("l.created_at", "<=", *filter.To)
	}
	pageSize := normalizePageSize(filter.Limit)
	var totalCount int64
	if err := s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM ledger_entries l WHERE `+strings.Join(conditions, " AND "), args...).Scan(&totalCount); err != nil {
		return nil, CursorPage{}, err
	}
	if !cursor.CreatedAt.IsZero() {
		args = append(args, cursor.CreatedAt, cursor.ID)
		conditions = append(conditions, fmt.Sprintf("(l.created_at,l.id) < ($%d,$%d)", len(args)-1, len(args)))
	}
	args = append(args, pageSize+1)
	rows, err := s.pool.Query(ctx, `
		SELECT l.id,l.user_id,target.email,target.name,l.kind,l.amount_microusd,l.balance_after_microusd,
		       l.note,COALESCE(actor.email,'system'),COALESCE(actor.name,'系统'),l.created_at
		FROM ledger_entries l
		JOIN users target ON target.id=l.user_id
		LEFT JOIN users actor ON actor.id=l.created_by
		WHERE `+strings.Join(conditions, " AND ")+`
		ORDER BY l.created_at DESC,l.id DESC
		LIMIT $`+fmt.Sprint(len(args)), args...)
	if err != nil {
		return nil, CursorPage{}, err
	}
	defer rows.Close()
	items := make([]domain.WalletAdjustment, 0, pageSize+1)
	for rows.Next() {
		var item domain.WalletAdjustment
		if err := rows.Scan(&item.ID, &item.UserID, &item.UserEmail, &item.UserName, &item.Kind,
			&item.AmountMicrousd, &item.BalanceAfterMicrousd, &item.Note, &item.CreatedByEmail,
			&item.CreatedByName, &item.CreatedAt); err != nil {
			return nil, CursorPage{}, err
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, CursorPage{}, err
	}
	page := CursorPage{
		PageSize: pageSize, HasMore: len(items) > pageSize,
		TotalCount: totalCount, TotalPages: totalPages(totalCount, pageSize),
	}
	if page.HasMore {
		items = items[:pageSize]
		last := items[len(items)-1]
		page.NextCursor = encodeHistoryCursor(last.CreatedAt, last.ID)
	}
	return items, page, nil
}

func scanRequest(row pgx.Row) (domain.RequestRecord, error) {
	var request domain.RequestRecord
	err := row.Scan(&request.ID, &request.UserID, &request.APIKeyID, &request.UpstreamChannelID, &request.Model, &request.Endpoint, &request.Status,
		&request.InputTokens, &request.CachedInputTokens, &request.OutputTokens, &request.ReservedMicrousd,
		&request.CostMicrousd, &request.TextCostMicrousd, &request.ImageCostMicrousd, &request.ImageCount,
		&request.BillingSource, &request.LatencyMS, &request.UpstreamRequestID, &request.ErrorCode,
		&request.CreatedAt, &request.FinishedAt, &request.OrganizationID)
	return request, err
}

const requestColumns = `id,user_id,api_key_id,COALESCE(upstream_channel_id::text,''),model,endpoint,status,input_tokens,cached_input_tokens,output_tokens,
	reserved_microusd,cost_microusd,text_cost_microusd,image_cost_microusd,image_count,billing_source,
	latency_ms,upstream_request_id,error_code,created_at,finished_at,COALESCE(organization_id::text,'')`

func (s *Store) RecentRequests(ctx context.Context, userID string, limit int) ([]domain.RequestRecord, error) {
	if limit < 1 || limit > 100 {
		limit = 20
	}
	rows, err := s.pool.Query(ctx, `SELECT `+requestColumns+` FROM requests WHERE user_id=$1 ORDER BY created_at DESC LIMIT $2`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]domain.RequestRecord, 0)
	for rows.Next() {
		item, err := scanRequest(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Store) ListUserRequestsPage(ctx context.Context, userID, cursorValue string, limit int) ([]domain.RequestRecord, CursorPage, error) {
	cursor, err := decodeHistoryCursor(cursorValue)
	if err != nil {
		return nil, CursorPage{}, err
	}
	pageSize := normalizePageSize(limit)
	var totalCount int64
	if err := s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM requests WHERE user_id=$1`, userID).Scan(&totalCount); err != nil {
		return nil, CursorPage{}, err
	}
	args := []any{userID}
	cursorCondition := ""
	if !cursor.CreatedAt.IsZero() {
		args = append(args, cursor.CreatedAt, cursor.ID)
		cursorCondition = fmt.Sprintf(" AND (created_at,id) < ($%d,$%d)", len(args)-1, len(args))
	}
	args = append(args, pageSize+1)
	rows, err := s.pool.Query(ctx, `SELECT `+requestColumns+` FROM requests
		WHERE user_id=$1`+cursorCondition+`
		ORDER BY created_at DESC,id DESC
		LIMIT $`+fmt.Sprint(len(args)), args...)
	if err != nil {
		return nil, CursorPage{}, err
	}
	defer rows.Close()
	items := make([]domain.RequestRecord, 0, pageSize+1)
	for rows.Next() {
		item, err := scanRequest(rows)
		if err != nil {
			return nil, CursorPage{}, err
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, CursorPage{}, err
	}
	page := CursorPage{
		PageSize: pageSize, HasMore: len(items) > pageSize,
		TotalCount: totalCount, TotalPages: totalPages(totalCount, pageSize),
	}
	if page.HasMore {
		items = items[:pageSize]
		last := items[len(items)-1]
		page.NextCursor = encodeHistoryCursor(last.CreatedAt, last.ID)
	}
	return items, page, nil
}

func (s *Store) ListAdminRequests(ctx context.Context, filter RequestHistoryFilter) ([]domain.RequestRecord, CursorPage, error) {
	if err := validateHistoryFilter(filter.HistoryFilter); err != nil {
		return nil, CursorPage{}, err
	}
	if filter.Status != "" && filter.Status != "reserved" && filter.Status != "completed" && filter.Status != "failed" && filter.Status != "reconcile" {
		return nil, CursorPage{}, ErrInvalidFilter
	}
	if len(filter.Model) > 120 || len(filter.Endpoint) > 160 {
		return nil, CursorPage{}, ErrInvalidFilter
	}
	cursor, err := decodeHistoryCursor(filter.Cursor)
	if err != nil {
		return nil, CursorPage{}, err
	}
	conditions := []string{"TRUE"}
	args := make([]any, 0, 9)
	addCondition := func(column, operator string, value any) {
		args = append(args, value)
		conditions = append(conditions, fmt.Sprintf("%s %s $%d", column, operator, len(args)))
	}
	if filter.UserID != "" {
		addCondition("r.user_id", "=", filter.UserID)
	}
	if filter.Status != "" {
		addCondition("r.status", "=", filter.Status)
	}
	if filter.Model != "" {
		addCondition("r.model", "=", filter.Model)
	}
	if filter.Endpoint != "" {
		addCondition("r.endpoint", "=", filter.Endpoint)
	}
	if filter.From != nil {
		addCondition("r.created_at", ">=", *filter.From)
	}
	if filter.To != nil {
		addCondition("r.created_at", "<=", *filter.To)
	}
	pageSize := normalizePageSize(filter.Limit)
	var totalCount int64
	if err := s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM requests r WHERE `+strings.Join(conditions, " AND "), args...).Scan(&totalCount); err != nil {
		return nil, CursorPage{}, err
	}
	if !cursor.CreatedAt.IsZero() {
		args = append(args, cursor.CreatedAt, cursor.ID)
		conditions = append(conditions, fmt.Sprintf("(r.created_at,r.id) < ($%d,$%d)", len(args)-1, len(args)))
	}
	args = append(args, pageSize+1)
	rows, err := s.pool.Query(ctx, `
		SELECT r.id,r.user_id,r.api_key_id,COALESCE(r.upstream_channel_id::text,''),COALESCE(ch.name,''),r.model,r.endpoint,r.status,
		       r.input_tokens,r.cached_input_tokens,r.output_tokens,r.reserved_microusd,r.cost_microusd,
		       r.text_cost_microusd,r.image_cost_microusd,r.image_count,r.billing_source,
		       r.latency_ms,r.upstream_request_id,r.error_code,r.created_at,r.finished_at,
		       u.email,u.name,k.name,COALESCE(r.organization_id::text,'')
		FROM requests r
		JOIN users u ON u.id=r.user_id
		JOIN api_keys k ON k.id=r.api_key_id
		LEFT JOIN openai_channels ch ON ch.id=r.upstream_channel_id
		WHERE `+strings.Join(conditions, " AND ")+`
		ORDER BY r.created_at DESC,r.id DESC
		LIMIT $`+fmt.Sprint(len(args)), args...)
	if err != nil {
		return nil, CursorPage{}, err
	}
	defer rows.Close()
	items := make([]domain.RequestRecord, 0, pageSize+1)
	for rows.Next() {
		var item domain.RequestRecord
		if err := rows.Scan(&item.ID, &item.UserID, &item.APIKeyID, &item.UpstreamChannelID, &item.UpstreamChannelName, &item.Model,
			&item.Endpoint, &item.Status, &item.InputTokens, &item.CachedInputTokens, &item.OutputTokens,
			&item.ReservedMicrousd, &item.CostMicrousd, &item.TextCostMicrousd, &item.ImageCostMicrousd,
			&item.ImageCount, &item.BillingSource, &item.LatencyMS, &item.UpstreamRequestID,
			&item.ErrorCode, &item.CreatedAt, &item.FinishedAt, &item.UserEmail, &item.UserName,
			&item.APIKeyName, &item.OrganizationID); err != nil {
			return nil, CursorPage{}, err
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, CursorPage{}, err
	}
	page := CursorPage{
		PageSize: pageSize, HasMore: len(items) > pageSize,
		TotalCount: totalCount, TotalPages: totalPages(totalCount, pageSize),
	}
	if page.HasMore {
		items = items[:pageSize]
		last := items[len(items)-1]
		page.NextCursor = encodeHistoryCursor(last.CreatedAt, last.ID)
	}
	return items, page, nil
}

func (s *Store) Dashboard(ctx context.Context, userID string) (domain.Dashboard, error) {
	var dashboard domain.Dashboard
	if err := s.pool.QueryRow(ctx, `
		SELECT w.balance_microusd,
		       COALESCE(SUM(r.reserved_microusd) FILTER (WHERE r.status='reserved'),0),
		       COALESCE(SUM(r.reserved_microusd) FILTER (WHERE r.status='reconcile'),0)
		FROM wallet_accounts w
		LEFT JOIN requests r ON r.user_id=w.user_id
		WHERE w.user_id=$1
		GROUP BY w.balance_microusd`, userID).Scan(
		&dashboard.BalanceMicrousd, &dashboard.ReservedMicrousd, &dashboard.ReconcileMicrousd); err != nil {
		return dashboard, err
	}
	if err := s.pool.QueryRow(ctx, `
		SELECT COALESCE(SUM(cost_microusd) FILTER (WHERE created_at >= date_trunc('day',now() AT TIME ZONE 'Asia/Shanghai') AT TIME ZONE 'Asia/Shanghai'),0),
		COALESCE(SUM(input_tokens + output_tokens) FILTER (WHERE status='completed' AND created_at >= date_trunc('day',now() AT TIME ZONE 'Asia/Shanghai') AT TIME ZONE 'Asia/Shanghai'),0),
		COALESCE(SUM(input_tokens + output_tokens) FILTER (WHERE status='completed'),0),
		COUNT(*) FILTER (WHERE created_at >= date_trunc('month',now() AT TIME ZONE 'Asia/Shanghai') AT TIME ZONE 'Asia/Shanghai'),
		COALESCE(100.0 * COUNT(*) FILTER (WHERE status='completed') / NULLIF(COUNT(*) FILTER (WHERE status IN ('completed','failed')),0),100)
		FROM requests WHERE user_id=$1`, userID).Scan(
		&dashboard.TodayMicrousd, &dashboard.TodayTokens, &dashboard.TotalTokens,
		&dashboard.MonthRequests, &dashboard.SuccessRate); err != nil {
		return dashboard, err
	}
	rows, err := s.pool.Query(ctx, `
		WITH days AS (SELECT generate_series((now() AT TIME ZONE 'Asia/Shanghai')::date - 6, (now() AT TIME ZONE 'Asia/Shanghai')::date, interval '1 day')::date AS day)
		SELECT to_char(d.day,'YYYY-MM-DD'),COUNT(r.id),COALESCE(SUM(r.cost_microusd),0)
		FROM days d LEFT JOIN requests r ON r.user_id=$1 AND r.created_at >= d.day AND r.created_at < d.day + interval '1 day'
		GROUP BY d.day ORDER BY d.day`, userID)
	if err != nil {
		return dashboard, err
	}
	for rows.Next() {
		var point domain.DailyUsage
		if err := rows.Scan(&point.Day, &point.Requests, &point.CostMicrousd); err != nil {
			rows.Close()
			return dashboard, err
		}
		dashboard.Series = append(dashboard.Series, point)
	}
	rows.Close()
	dashboard.Recent, err = s.RecentRequests(ctx, userID, 8)
	if err != nil {
		return dashboard, err
	}
	var enabled, healthy, priced bool
	err = s.pool.QueryRow(ctx, `
		SELECT EXISTS(SELECT 1 FROM openai_channels WHERE enabled=true),
		EXISTS(SELECT 1 FROM openai_channels WHERE enabled=true AND last_healthy=true),
		EXISTS(SELECT 1 FROM model_prices WHERE active=true)`).Scan(&enabled, &healthy, &priced)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return dashboard, err
	}
	dashboard.OpenAIReady = enabled && priced
	dashboard.OpenAIHealthy = enabled && healthy
	return dashboard, nil
}

func (s *Store) MarkStaleReservations(ctx context.Context, olderThan time.Duration) (int64, error) {
	if olderThan <= 0 {
		return 0, errors.New("stale reservation age must be positive")
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return 0, err
	}
	defer rollbackAccounting(tx)
	cutoff := time.Now().Add(-olderThan)
	// Lock request rows first, matching FinalizeRequest, FailRequest and manual
	// reconciliation. The explicit order keeps concurrent startup/recovery work
	// from creating an inverse request -> key / key -> request lock cycle.
	rows, err := tx.Query(ctx, `
		SELECT id FROM requests
		WHERE status='reserved' AND created_at < $1
		ORDER BY created_at,id
		LIMIT 100
		FOR UPDATE SKIP LOCKED`, cutoff)
	if err != nil {
		return 0, fmt.Errorf("lock stale reservations: %w", err)
	}
	ids := make([]string, 0, 100)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, err
	}
	rows.Close()
	if len(ids) == 0 {
		return 0, nil
	}
	if _, err := tx.Exec(ctx, `
		UPDATE single_use_image_keys s
		SET state='reconcile',updated_at=now()
		FROM requests r
		WHERE s.request_id=r.id AND s.state='processing' AND r.status='reserved' AND r.id=ANY($1::uuid[])`, ids); err != nil {
		return 0, fmt.Errorf("mark stale single-use keys: %w", err)
	}
	result, err := tx.Exec(ctx, `UPDATE requests SET status='reconcile',error_code='reservation_timeout',finished_at=now() WHERE status='reserved' AND id=ANY($1::uuid[])`, ids)
	if err != nil {
		return 0, fmt.Errorf("mark stale reservations: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return result.RowsAffected(), nil
}
