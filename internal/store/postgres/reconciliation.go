package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strings"

	"github.com/jackc/pgx/v5"

	"relay/internal/domain"
)

var ErrRequestNotReconcilable = errors.New("request is no longer awaiting review")
var ErrImageKeyReviewRequired = errors.New("single-use image key requires its dedicated review flow")
var ErrReviewUserMismatch = errors.New("request does not belong to the selected user")

type RequestReviewDetail struct {
	Request               domain.RequestRecord `json:"request"`
	SingleUseImageKey     bool                 `json:"single_use_image_key"`
	WalletBalanceMicrousd int64                `json:"wallet_balance_microusd"`
	ChannelName           string               `json:"channel_name"`
	CallLog               *domain.APICallLog   `json:"call_log"`
	History               []AuditLog           `json:"history"`
}

type ReconciliationResult struct {
	RequestID            string `json:"request_id"`
	Status               string `json:"status"`
	CostMicrousd         int64  `json:"cost_microusd"`
	BalanceDeltaMicrousd int64  `json:"balance_delta_microusd"`
	BalanceMicrousd      int64  `json:"balance_microusd"`
}

func (s *Store) RequestReviewDetail(ctx context.Context, requestID string) (RequestReviewDetail, error) {
	var detail RequestReviewDetail
	request, err := scanRequest(s.pool.QueryRow(ctx, `SELECT `+requestColumns+` FROM requests WHERE id=$1`, requestID))
	if errors.Is(err, pgx.ErrNoRows) {
		return detail, ErrNotFound
	}
	if err != nil {
		return detail, err
	}
	detail.Request = request
	requestID = request.ID
	err = s.pool.QueryRow(ctx, `
		SELECT u.email,u.name,k.name,w.balance_microusd,COALESCE(c.name,''),
		       EXISTS(SELECT 1 FROM single_use_image_keys WHERE api_key_id=k.id)
		FROM users u JOIN api_keys k ON k.user_id=u.id
		JOIN wallet_accounts w ON w.user_id=u.id
		LEFT JOIN openai_channels c ON c.id=$3::uuid
		WHERE u.id=$1 AND k.id=$2`, request.UserID, request.APIKeyID, nullableUUID(request.UpstreamChannelID)).Scan(
		&detail.Request.UserEmail, &detail.Request.UserName, &detail.Request.APIKeyName,
		&detail.WalletBalanceMicrousd, &detail.ChannelName, &detail.SingleUseImageKey)
	if err != nil {
		return detail, err
	}
	var logID string
	if request.OrganizationID != "" {
		org, err := s.Organization(ctx, request.OrganizationID)
		if err != nil {
			return detail, err
		}
		detail.WalletBalanceMicrousd = org.BalanceMicrousd
	}
	err = s.pool.QueryRow(ctx, `SELECT id FROM api_call_logs WHERE request_id=$1 ORDER BY created_at DESC,id DESC LIMIT 1`, requestID).Scan(&logID)
	if err == nil {
		log, err := s.APICallLogByID(ctx, logID)
		if err != nil && !errors.Is(err, ErrNotFound) {
			return detail, err
		}
		if err == nil {
			detail.CallLog = &log
		}
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return detail, err
	}
	rows, err := s.pool.Query(ctx, `
		SELECT a.id,COALESCE(a.actor_user_id::text,''),COALESCE(u.email,''),COALESCE(u.name,''),
		       a.action,a.target_type,a.target_id,a.metadata,a.created_at
		FROM audit_logs a LEFT JOIN users u ON u.id=a.actor_user_id
		WHERE a.target_type='request' AND a.target_id=$1
		ORDER BY a.created_at DESC,a.id DESC LIMIT 50`, requestID)
	if err != nil {
		return detail, err
	}
	defer rows.Close()
	detail.History = make([]AuditLog, 0)
	for rows.Next() {
		var item AuditLog
		if err := rows.Scan(&item.ID, &item.ActorUserID, &item.ActorEmail, &item.ActorName, &item.Action, &item.TargetType, &item.TargetID, &item.Metadata, &item.CreatedAt); err != nil {
			return detail, err
		}
		detail.History = append(detail.History, item)
	}
	return detail, rows.Err()
}

// ResolveRequest commits the request, wallet, ledger and audit as one transaction.
// The request row lock also serializes this operation with gateway finalization.
func (s *Store) ResolveRequest(ctx context.Context, actorID, requestID string, input domain.ReconciliationInput) (ReconciliationResult, error) {
	return s.resolveRequest(ctx, actorID, requestID, "", "", input)
}

func (s *Store) resolveRequest(ctx context.Context, actorID, requestID, expectedUserID, batchID string, input domain.ReconciliationInput) (ReconciliationResult, error) {
	var result ReconciliationResult
	input.Note = strings.TrimSpace(input.Note)
	if err := input.Validate(); err != nil {
		return result, err
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return result, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	request, err := scanRequest(tx.QueryRow(ctx, `SELECT `+requestColumns+` FROM requests WHERE id=$1 FOR UPDATE`, requestID))
	if errors.Is(err, pgx.ErrNoRows) {
		return result, ErrNotFound
	}
	if err != nil {
		return result, err
	}
	if expectedUserID != "" && request.UserID != expectedUserID {
		return result, ErrReviewUserMismatch
	}
	if request.Status != "reconcile" {
		return result, ErrRequestNotReconcilable
	}
	requestID = request.ID
	var isImageKey bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM single_use_image_keys WHERE api_key_id=$1)`, request.APIKeyID).Scan(&isImageKey); err != nil {
		return result, err
	}
	if isImageKey {
		return result, ErrImageKeyReviewRequired
	}
	var balance int64
	if request.OrganizationID != "" {
		if err := organizationScope(ctx, tx, request.OrganizationID); err != nil {
			return result, err
		}
		if err := tx.QueryRow(ctx, `SELECT balance_microusd FROM organizations WHERE id=$1 FOR UPDATE`, request.OrganizationID).Scan(&balance); err != nil {
			return result, err
		}
	} else if err := tx.QueryRow(ctx, `SELECT balance_microusd FROM wallet_accounts WHERE user_id=$1 FOR UPDATE`, request.UserID).Scan(&balance); err != nil {
		return result, err
	}
	beforeBalance := balance
	status := request.Status
	cost := request.CostMicrousd
	textCost, imageCost, imageCount := request.TextCostMicrousd, request.ImageCostMicrousd, request.ImageCount
	usage := domain.Usage{InputTokens: request.InputTokens, CachedInputTokens: request.CachedInputTokens, OutputTokens: request.OutputTokens}
	var delta int64
	if input.Action != "note" {
		status, cost, textCost, imageCost, imageCount = "failed", 0, 0, 0, 0
		billingSource := "no_charge"
		if input.Action == "settle" {
			status, billingSource = "completed", "manual"
			textCost, imageCost, imageCount = *input.Settlement.TextCostMicrousd, *input.Settlement.ImageCostMicrousd, input.Settlement.ImageCount
			cost = textCost + imageCost
			if input.Settlement.Usage != nil {
				usage = *input.Settlement.Usage
			}
		}
		delta = request.ReservedMicrousd - cost
		if delta < 0 && balance < -delta {
			return result, ErrInsufficientBalance
		}
		if delta > 0 && balance > math.MaxInt64-delta {
			return result, errors.New("wallet balance overflow")
		}
		if input.Action == "settle" && request.OrganizationID == "" {
			if _, err := tx.Exec(ctx, `SELECT referral_consume_funding($1,$2,$3)`, request.UserID, requestID, cost); err != nil {
				return result, err
			}
		}
		balance += delta
		if request.OrganizationID != "" {
			var err error
			balance, err = settleOrganizationBalance(ctx, tx, request.OrganizationID, request.UserID, requestID, request.ReservedMicrousd, cost, "人工核对："+input.Note, actorID)
			if err != nil {
				return result, err
			}
		} else if _, err := tx.Exec(ctx, `UPDATE wallet_accounts SET balance_microusd=$2,updated_at=now() WHERE user_id=$1`, request.UserID, balance); err != nil {
			return result, err
		}
		if delta != 0 && request.OrganizationID == "" {
			kind := "refund"
			if delta < 0 {
				kind = "settle_adjustment"
			}
			if _, err := tx.Exec(ctx, `
				INSERT INTO ledger_entries(user_id,request_id,kind,amount_microusd,balance_after_microusd,note,created_by)
				VALUES($1,$2,$3,$4,$5,$6,$7)`, request.UserID, requestID, kind, delta, balance, "人工核对："+input.Note, actorID); err != nil {
				return result, err
			}
		}
		// Preserve the original error and timestamps as evidence of the API failure.
		if _, err := tx.Exec(ctx, `
			UPDATE requests SET status=$2,cost_microusd=$3,text_cost_microusd=$4,image_cost_microusd=$5,
			image_count=$6,billing_source=$7,input_tokens=$8,cached_input_tokens=$9,output_tokens=$10,
			finished_at=COALESCE(finished_at,now()) WHERE id=$1`, requestID, status, cost, textCost, imageCost, imageCount,
			billingSource, usage.InputTokens, usage.CachedInputTokens, usage.OutputTokens); err != nil {
			return result, err
		}
	}
	metadata, err := json.Marshal(map[string]any{
		"organization_id": request.OrganizationID,
		"batch_id":        batchID,
		"note":            input.Note, "user_id": request.UserID, "model": request.Model, "endpoint": request.Endpoint,
		"previous_status": request.Status, "status": status, "original_error_code": request.ErrorCode,
		"previous_usage":         domain.Usage{InputTokens: request.InputTokens, CachedInputTokens: request.CachedInputTokens, OutputTokens: request.OutputTokens},
		"previous_cost_microusd": request.CostMicrousd,
		"reserved_microusd":      request.ReservedMicrousd, "cost_microusd": cost,
		"text_cost_microusd": textCost, "image_cost_microusd": imageCost, "image_count": imageCount,
		"balance_delta_microusd": delta, "balance_before_microusd": beforeBalance, "balance_after_microusd": balance,
		"usage": usage, "usage_provided": input.Settlement != nil && input.Settlement.Usage != nil,
	})
	if err != nil {
		return result, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO audit_logs(actor_user_id,action,target_type,target_id,metadata)
		VALUES($1,$2,'request',$3,$4)`, actorID, "request.reconcile."+input.Action, requestID, metadata); err != nil {
		return result, err
	}
	if request.OrganizationID != "" {
		if err := organizationAudit(ctx, tx, request.OrganizationID, actorID, "request.reconcile."+input.Action, requestID, map[string]any{"note": input.Note, "cost_microusd": cost, "balance_delta_microusd": delta}); err != nil {
			return result, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return result, err
	}
	return ReconciliationResult{RequestID: requestID, Status: status, CostMicrousd: cost, BalanceDeltaMicrousd: delta, BalanceMicrousd: balance}, nil
}
