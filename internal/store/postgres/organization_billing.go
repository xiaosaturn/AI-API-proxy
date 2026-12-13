package postgres

import (
	"context"
	"errors"
	"math"
	"slices"

	"github.com/jackc/pgx/v5"
	"relay/internal/domain"
)

func reserveOrganizationRequest(ctx context.Context, tx pgx.Tx, org, user, key, model, endpoint string, amount int64) (Reservation, error) {
	if err := organizationScope(ctx, tx, org); err != nil {
		return Reservation{}, err
	}
	var balance int64
	var state string
	var models []string
	if err := tx.QueryRow(ctx, `SELECT balance_microusd,status,model_allowlist FROM organizations WHERE id=$1 FOR UPDATE`, org).Scan(&balance, &state, &models); err != nil {
		return Reservation{}, err
	}
	if state != "active" || len(models) > 0 && !slices.Contains(models, model) {
		return Reservation{}, ErrOrganizationDenied
	}
	var limit, spent, reserved int64
	var memberState string
	var memberModels []string
	if err := tx.QueryRow(ctx, `SELECT spending_limit_microusd,spent_microusd,reserved_microusd,status,model_allowlist FROM organization_members WHERE organization_id=$1 AND user_id=$2 FOR UPDATE`, org, user).Scan(&limit, &spent, &reserved, &memberState, &memberModels); err != nil {
		return Reservation{}, err
	}
	if memberState != "active" || len(memberModels) > 0 && !slices.Contains(memberModels, model) {
		return Reservation{}, ErrOrganizationDenied
	}
	var active bool
	if err := tx.QueryRow(ctx, `SELECT k.status='active' AND u.status='active' AND NOT u.must_change_password FROM api_keys k JOIN users u ON u.id=k.user_id WHERE k.id=$1 AND k.user_id=$2 AND k.organization_id=$3`, key, user, org).Scan(&active); err != nil {
		return Reservation{}, err
	}
	if !active {
		return Reservation{}, ErrOrganizationDenied
	}
	if balance < amount {
		return Reservation{}, ErrInsufficientBalance
	}
	if spent > limit || reserved > limit-spent || amount > limit-spent-reserved {
		return Reservation{}, ErrEmployeeLimit
	}
	balance -= amount
	var id string
	if err := tx.QueryRow(ctx, `INSERT INTO requests(user_id,api_key_id,model,endpoint,status,reserved_microusd,billing_source) VALUES($1,$2,$3,$4,'reserved',$5,'pending') RETURNING id`, user, key, model, endpoint, amount).Scan(&id); err != nil {
		return Reservation{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE organizations SET balance_microusd=$2 WHERE id=$1`, org, balance); err != nil {
		return Reservation{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE organization_members SET reserved_microusd=reserved_microusd+$3 WHERE organization_id=$1 AND user_id=$2`, org, user, amount); err != nil {
		return Reservation{}, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO organization_ledger(organization_id,user_id,request_id,amount_microusd,balance_after_microusd,kind,note) VALUES($1,$2,$3,$4,$5,'reserve','请求额度预留')`, org, user, id, -amount, balance); err != nil {
		return Reservation{}, err
	}
	return Reservation{RequestID: id, Balance: balance}, tx.Commit(ctx)
}

// Caller holds the request lock. All enterprise money mutations then lock the
// company wallet before member budget, including manual reconciliation.
func settleOrganizationBalance(ctx context.Context, tx pgx.Tx, org, user, request string, reserved, cost int64, note, actor string) (int64, error) {
	if err := organizationScope(ctx, tx, org); err != nil {
		return 0, err
	}
	var balance int64
	if err := tx.QueryRow(ctx, `SELECT balance_microusd FROM organizations WHERE id=$1 FOR UPDATE`, org).Scan(&balance); err != nil {
		return 0, err
	}
	var limit, spent, held int64
	if err := tx.QueryRow(ctx, `SELECT spending_limit_microusd,spent_microusd,reserved_microusd FROM organization_members WHERE organization_id=$1 AND user_id=$2 FOR UPDATE`, org, user).Scan(&limit, &spent, &held); err != nil {
		return 0, err
	}
	if held < reserved {
		return 0, errors.New("enterprise reservation mismatch")
	}
	if cost < 0 || spent > math.MaxInt64-cost {
		return 0, ErrEmployeeLimit
	}
	if cost > reserved && (spent > limit || held-reserved > limit-spent || cost > limit-spent-(held-reserved)) {
		return 0, ErrEmployeeLimit
	}
	delta := reserved - cost
	if delta < 0 && balance < -delta {
		return 0, ErrInsufficientBalance
	}
	if delta > 0 && balance > math.MaxInt64-delta {
		return 0, ErrOrganizationInput
	}
	balance += delta
	if _, err := tx.Exec(ctx, `UPDATE organizations SET balance_microusd=$2 WHERE id=$1`, org, balance); err != nil {
		return 0, err
	}
	if _, err := tx.Exec(ctx, `UPDATE organization_members SET reserved_microusd=reserved_microusd-$3,spent_microusd=spent_microusd+$4 WHERE organization_id=$1 AND user_id=$2`, org, user, reserved, cost); err != nil {
		return 0, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO organization_ledger(organization_id,user_id,request_id,amount_microusd,balance_after_microusd,kind,note,created_by) VALUES($1,$2,$3,$4,$5,'settle',$6,$7)`, org, user, request, delta, balance, note, nullableUUID(actor)); err != nil {
		return 0, err
	}
	return balance, nil
}
func finalizeOrganizationRequest(ctx context.Context, tx pgx.Tx, org, user, request string, reserved, cost int64, s domain.RequestSettlement, latency int64, upstream string) error {
	if _, err := settleOrganizationBalance(ctx, tx, org, user, request, reserved, cost, "实际用量结算", ""); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `UPDATE requests SET status='completed',input_tokens=$2,cached_input_tokens=$3,output_tokens=$4,cost_microusd=$5,text_cost_microusd=$6,image_cost_microusd=$7,image_count=$8,billing_source=$9,latency_ms=$10,upstream_request_id=$11,finished_at=now() WHERE id=$1`, request, s.Usage.InputTokens, s.Usage.CachedInputTokens, s.Usage.OutputTokens, cost, s.TextCostMicrousd, s.ImageCostMicrousd, s.ImageCount, s.BillingSource, latency, upstream)
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}
func failOrganizationRequest(ctx context.Context, tx pgx.Tx, org, user, request string, reserved int64, code string, latency int64, uncertain bool) error {
	if !uncertain {
		if _, err := settleOrganizationBalance(ctx, tx, org, user, request, reserved, 0, "失败退回预留额度", ""); err != nil {
			return err
		}
	}
	status, source := "failed", "no_charge"
	if uncertain {
		status, source = "reconcile", "pending"
	}
	if _, err := tx.Exec(ctx, `UPDATE requests SET status=$2,billing_source=$3,error_code=$4,latency_ms=$5,finished_at=now() WHERE id=$1`, request, status, source, code, latency); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
