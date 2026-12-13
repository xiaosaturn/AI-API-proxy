package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"math/big"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

var ErrReferralDenied = errors.New("仅正常状态的个人用户可使用邀请奖励")
var ErrReferralInput = errors.New("邀请或充值参数不正确")
var ErrReferralUnavailable = errors.New("邀请功能已暂停")
var ErrReferralReward = errors.New("可兑换奖励未达到最低金额，或奖励已兑换")
var ErrReferralRefund = errors.New("充值已消耗、额度被预留或已经退款，不能自动退款")
var ErrReferralRedeemed = errors.New("奖励已兑换或已撤销，不能直接撤销；请人工核对")

type ReferralSettings struct {
	Enabled                   bool  `json:"enabled"`
	RatePPM                   int   `json:"rate_ppm"`
	WindowDays                int   `json:"window_days"`
	HoldDays                  int   `json:"hold_days"`
	DefaultQuota              int   `json:"default_quota"`
	ExchangeCNYMicros         int64 `json:"exchange_cny_micros"`
	MinRewardMicros           int64 `json:"min_reward_micros"`
	RegistrationBonusMicrousd int64 `json:"registration_bonus_microusd"`
}
type referralQuery interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func readReferralSettings(ctx context.Context, q referralQuery) (ReferralSettings, error) {
	var v ReferralSettings
	err := q.QueryRow(ctx, `SELECT enabled,rate_ppm,window_days,hold_days,default_quota,exchange_cny_micros,min_reward_micros,registration_bonus_microusd FROM referral_settings WHERE singleton`).Scan(&v.Enabled, &v.RatePPM, &v.WindowDays, &v.HoldDays, &v.DefaultQuota, &v.ExchangeCNYMicros, &v.MinRewardMicros, &v.RegistrationBonusMicrousd)
	return v, err
}
func (s *Store) ReferralSettings(ctx context.Context) (ReferralSettings, error) {
	return readReferralSettings(ctx, s.pool)
}
func (s *Store) UpdateReferralSettings(ctx context.Context, actor string, v ReferralSettings) error {
	if v.RatePPM < 0 || v.RatePPM > 500000 || v.WindowDays < 1 || v.WindowDays > 365 || v.HoldDays < 0 || v.HoldDays > 90 || v.DefaultQuota < 1 || v.DefaultQuota > 1000 || v.ExchangeCNYMicros < 100000 || v.ExchangeCNYMicros > 100000000 || v.MinRewardMicros < 10000 || v.MinRewardMicros > 1000000000 || v.RegistrationBonusMicrousd < 0 || v.RegistrationBonusMicrousd > 1000000000 {
		return ErrReferralInput
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer rollbackAccounting(tx)
	if _, err = tx.Exec(ctx, `UPDATE referral_settings SET enabled=$1,rate_ppm=$2,window_days=$3,hold_days=$4,default_quota=$5,exchange_cny_micros=$6,min_reward_micros=$7,registration_bonus_microusd=$8 WHERE singleton`, v.Enabled, v.RatePPM, v.WindowDays, v.HoldDays, v.DefaultQuota, v.ExchangeCNYMicros, v.MinRewardMicros, v.RegistrationBonusMicrousd); err != nil {
		return err
	}
	if err = referralAudit(ctx, tx, actor, "settings", actor, v); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
func referralAudit(ctx context.Context, tx pgx.Tx, actor, action, target string, metadata any) error {
	body, err := json.Marshal(metadata)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO audit_logs(actor_user_id,action,target_type,target_id,metadata) VALUES($1,$2,'referral',$3,$4)`, actor, "referral."+action, target, body)
	return err
}
func referralWallet(ctx context.Context, tx pgx.Tx, uid string) (int64, error) {
	var balance int64
	err := tx.QueryRow(ctx, `SELECT w.balance_microusd FROM wallet_accounts w JOIN users u ON u.id=w.user_id WHERE u.id=$1 AND u.status='active' AND u.role='user' AND u.organization_id IS NULL FOR UPDATE OF w`, uid).Scan(&balance)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrReferralDenied
	}
	return balance, err
}

type ReferralInvitation struct {
	Code       string `json:"code"`
	Ciphertext string `json:"-"`
	MaxUses    int    `json:"max_uses"`
	UsedCount  int    `json:"used_count"`
	Revoked    bool   `json:"revoked"`
}

func (s *Store) ReferralInvitation(ctx context.Context, uid string) (ReferralInvitation, error) {
	var v ReferralInvitation
	err := s.pool.QueryRow(ctx, `SELECT COALESCE(code_ciphertext,''),max_uses,used_count,revoked_at IS NOT NULL FROM invitations WHERE referrer_user_id=$1`, uid).Scan(&v.Ciphertext, &v.MaxUses, &v.UsedCount, &v.Revoked)
	if errors.Is(err, pgx.ErrNoRows) {
		return v, nil
	}
	return v, err
}
func (s *Store) CreateReferralInvitation(ctx context.Context, uid, digest, ciphertext string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer rollbackAccounting(tx)
	if _, err = referralWallet(ctx, tx, uid); err != nil {
		return err
	}
	rules, err := readReferralSettings(ctx, tx)
	if err != nil {
		return err
	}
	if !rules.Enabled {
		return ErrReferralUnavailable
	}
	// Wallet lock serializes creation; a revoked/exhausted code is never regenerated.
	tag, err := tx.Exec(ctx, `INSERT INTO invitations(code_digest,code_ciphertext,referrer_user_id,created_by,max_uses) VALUES($1,$2,$3,$3,$4) ON CONFLICT(referrer_user_id) WHERE referrer_user_id IS NOT NULL DO NOTHING`, digest, ciphertext, uid, rules.DefaultQuota)
	if err != nil {
		return err
	}
	if tag.RowsAffected() > 0 {
		if err = referralAudit(ctx, tx, uid, "invitation.create", uid, map[string]any{"quota": rules.DefaultQuota}); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}
func (s *Store) UpdateReferralInvitation(ctx context.Context, actor, uid string, quota int, enabled bool) error {
	if quota < 1 || quota > 1000 {
		return ErrReferralInput
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer rollbackAccounting(tx)
	tag, err := tx.Exec(ctx, `UPDATE invitations SET max_uses=$2,revoked_at=CASE WHEN $3 THEN NULL ELSE COALESCE(revoked_at,now()) END WHERE referrer_user_id=$1 AND used_count<=$2`, uid, quota, enabled)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrReferralInput
	}
	if err = referralAudit(ctx, tx, actor, "invitation.update", uid, map[string]any{"quota": quota, "enabled": enabled}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

type ReferralRecharge struct {
	Email            string `json:"email"`
	PaymentReference string `json:"payment_reference"`
	PaidCNYFen       int64  `json:"paid_cny_fen"`
	PaidMicrousd     int64  `json:"paid_microusd"`
	BonusMicrousd    int64  `json:"bonus_microusd"`
	Note             string `json:"note"`
}

func (s *Store) CreateReferralRecharge(ctx context.Context, actor string, v ReferralRecharge) (string, error) {
	v.Email = strings.ToLower(strings.TrimSpace(v.Email))
	v.PaymentReference = strings.TrimSpace(v.PaymentReference)
	if len(v.PaymentReference) < 1 || len(v.PaymentReference) > 120 || v.PaidCNYFen < 1 || v.PaidCNYFen > 100000000 || v.PaidMicrousd < 1 || v.PaidMicrousd > 1000000000000 || v.BonusMicrousd < 0 || v.BonusMicrousd > 1000000000000 || len(v.Note) > 1000 {
		return "", ErrReferralInput
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer rollbackAccounting(tx)
	var uid string
	if err = tx.QueryRow(ctx, `SELECT id FROM users WHERE lower(email)=$1`, v.Email).Scan(&uid); err != nil {
		return "", ErrReferralInput
	}
	balance, err := referralWallet(ctx, tx, uid)
	if err != nil {
		return "", err
	}
	// A payment reference may credit the wallet at most once, even on retries.
	var id string
	if err = tx.QueryRow(ctx, `INSERT INTO referral_recharges(user_id,payment_reference,paid_cny_fen,paid_microusd,bonus_microusd,note,created_by) VALUES($1,$2,$3,$4,$5,$6,$7) RETURNING id`, uid, v.PaymentReference, v.PaidCNYFen, v.PaidMicrousd, v.BonusMicrousd, v.Note, actor).Scan(&id); err != nil {
		return "", err
	}
	if _, err = tx.Exec(ctx, `SELECT referral_ensure_funding($1)`, uid); err != nil {
		return "", err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO wallet_funding_lots(user_id,source,recharge_id,original_microusd,remaining_microusd,paid_cny_micros) VALUES($1,'paid',$2,$3,$3,$4)`, uid, id, v.PaidMicrousd, v.PaidCNYFen*10000); err != nil {
		return "", err
	}
	if v.BonusMicrousd > 0 {
		if _, err = tx.Exec(ctx, `INSERT INTO wallet_funding_lots(user_id,source,recharge_id,original_microusd,remaining_microusd) VALUES($1,'bonus',$2,$3,$3)`, uid, id, v.BonusMicrousd); err != nil {
			return "", err
		}
	}
	if err = referralCredit(ctx, tx, uid, actor, v.PaidMicrousd, balance+v.PaidMicrousd, "实付充值："+v.PaymentReference); err != nil {
		return "", err
	}
	if v.BonusMicrousd > 0 {
		if err = referralCredit(ctx, tx, uid, actor, v.BonusMicrousd, balance+v.PaidMicrousd+v.BonusMicrousd, "充值赠送："+v.PaymentReference); err != nil {
			return "", err
		}
	}
	if err = referralAudit(ctx, tx, actor, "recharge.create", id, v); err != nil {
		return "", err
	}
	return id, tx.Commit(ctx)
}
func referralCredit(ctx context.Context, tx pgx.Tx, uid, actor string, delta, balance int64, note string) error {
	if _, err := tx.Exec(ctx, `UPDATE wallet_accounts SET balance_microusd=$2,updated_at=now() WHERE user_id=$1`, uid, balance); err != nil {
		return err
	}
	kind := "credit"
	if delta < 0 {
		kind = "debit"
	}
	_, err := tx.Exec(ctx, `INSERT INTO ledger_entries(user_id,kind,amount_microusd,balance_after_microusd,note,created_by) VALUES($1,$2,$3,$4,$5,$6)`, uid, kind, delta, balance, note, actor)
	return err
}
func (s *Store) RefundReferralRecharge(ctx context.Context, actor, id, note string) error {
	if strings.TrimSpace(note) == "" || len(note) > 1000 {
		return ErrReferralInput
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer rollbackAccounting(tx)
	var uid string
	if err = tx.QueryRow(ctx, `SELECT user_id FROM referral_recharges WHERE id=$1`, id).Scan(&uid); err != nil {
		return err
	}
	var balance int64
	if err = tx.QueryRow(ctx, `SELECT balance_microusd FROM wallet_accounts WHERE user_id=$1 FOR UPDATE`, uid).Scan(&balance); err != nil {
		return err
	}
	var amount int64
	var unused bool
	if err = tx.QueryRow(ctx, `SELECT paid_microusd+bonus_microusd,refunded_at IS NULL FROM referral_recharges WHERE id=$1 FOR UPDATE`, id).Scan(&amount, &unused); err != nil {
		return err
	}
	if !unused || balance < amount {
		return ErrReferralRefund
	}
	if err = tx.QueryRow(ctx, `SELECT COALESCE(bool_and(original_microusd=remaining_microusd),false) FROM wallet_funding_lots WHERE recharge_id=$1`, id).Scan(&unused); err != nil {
		return err
	}
	if !unused {
		return ErrReferralRefund
	}
	if _, err = tx.Exec(ctx, `UPDATE wallet_funding_lots SET remaining_microusd=0 WHERE recharge_id=$1`, id); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `UPDATE referral_recharges SET refunded_at=now(),refund_note=$2 WHERE id=$1`, id, note); err != nil {
		return err
	}
	if err = referralCredit(ctx, tx, uid, actor, -amount, balance-amount, "未消耗充值退款："+note); err != nil {
		return err
	}
	if err = referralAudit(ctx, tx, actor, "recharge.refund", id, map[string]string{"note": note}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
func (s *Store) ExchangeReferralReward(ctx context.Context, uid, key string) (json.RawMessage, error) {
	if len(key) < 8 || len(key) > 100 {
		return nil, ErrReferralInput
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer rollbackAccounting(tx)
	balance, err := referralWallet(ctx, tx, uid)
	if err != nil {
		return nil, err
	}
	var result json.RawMessage
	err = tx.QueryRow(ctx, `SELECT to_jsonb(e) FROM referral_exchanges e WHERE user_id=$1 AND idempotency_key=$2`, uid, key).Scan(&result)
	if err == nil {
		return result, tx.Commit(ctx)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	rules, err := readReferralSettings(ctx, tx)
	if err != nil {
		return nil, err
	}
	// Pausing new invitations/rewards does not confiscate previously earned credit.
	rows, err := tx.Query(ctx, `SELECT id,reward_cny_micros FROM referral_commissions WHERE referrer_user_id=$1 AND available_at<=now() AND exchange_id IS NULL AND revoked_at IS NULL ORDER BY id FOR UPDATE`, uid)
	if err != nil {
		return nil, err
	}
	ids := []string{}
	var total int64
	for rows.Next() {
		var id string
		var amount int64
		if err = rows.Scan(&id, &amount); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
		total += amount
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	if total < rules.MinRewardMicros {
		return nil, ErrReferralReward
	}
	creditBig := new(big.Int).Mul(big.NewInt(total), big.NewInt(1000000))
	creditBig.Quo(creditBig, big.NewInt(rules.ExchangeCNYMicros))
	if !creditBig.IsInt64() || creditBig.Sign() <= 0 {
		return nil, ErrReferralInput
	}
	credit := creditBig.Int64()
	var id string
	if err = tx.QueryRow(ctx, `INSERT INTO referral_exchanges(user_id,idempotency_key,reward_cny_micros,credit_microusd,exchange_cny_micros) VALUES($1,$2,$3,$4,$5) RETURNING id`, uid, key, total, credit, rules.ExchangeCNYMicros).Scan(&id); err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, `UPDATE referral_commissions SET exchange_id=$2 WHERE id=ANY($1::uuid[])`, ids, id); err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, `SELECT referral_ensure_funding($1)`, uid); err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO wallet_funding_lots(user_id,source,original_microusd,remaining_microusd) VALUES($1,'reward',$2,$2)`, uid, credit); err != nil {
		return nil, err
	}
	if err = referralCredit(ctx, tx, uid, uid, credit, balance+credit, "邀请奖励兑换（不可提现、不参与返佣）"); err != nil {
		return nil, err
	}
	if err = referralAudit(ctx, tx, uid, "exchange", id, map[string]any{"reward_cny_micros": total, "credit_microusd": credit, "exchange_cny_micros": rules.ExchangeCNYMicros}); err != nil {
		return nil, err
	}
	if err = tx.QueryRow(ctx, `SELECT to_jsonb(e) FROM referral_exchanges e WHERE id=$1`, id).Scan(&result); err != nil {
		return nil, err
	}
	return result, tx.Commit(ctx)
}
func (s *Store) RevokeReferralCommission(ctx context.Context, actor, id, note string) error {
	if strings.TrimSpace(note) == "" || len(note) > 1000 {
		return ErrReferralInput
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer rollbackAccounting(tx)
	var uid string
	if err = tx.QueryRow(ctx, `SELECT referrer_user_id FROM referral_commissions WHERE id=$1`, id).Scan(&uid); err != nil {
		return err
	}
	// Same lock order as exchange: wallet before commission.
	if _, err = tx.Exec(ctx, `SELECT user_id FROM wallet_accounts WHERE user_id=$1 FOR UPDATE`, uid); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `UPDATE referral_commissions SET revoked_at=now(),revoke_note=$2 WHERE id=$1 AND exchange_id IS NULL AND revoked_at IS NULL`, id, note)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrReferralRedeemed
	}
	if err = referralAudit(ctx, tx, actor, "commission.revoke", id, map[string]string{"note": note}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

type ReferralFilter struct {
	Kind, Owner, Search, Status string
	From, Until                 *time.Time
	Page, PageSize              int
}
type ReferralPage struct {
	Items    json.RawMessage `json:"items"`
	Total    int64           `json:"total"`
	Page     int             `json:"page"`
	PageSize int             `json:"page_size"`
}

func (s *Store) ReferralList(ctx context.Context, f ReferralFilter) (ReferralPage, error) {
	result := ReferralPage{Items: json.RawMessage("[]"), Page: f.Page, PageSize: f.PageSize}
	if f.Page < 1 || f.Page > 100000 || f.PageSize < 1 || f.PageSize > 100 {
		return result, ErrReferralInput
	}
	// Every collection has the same internal filter columns. Only explicit public
	// fields are emitted for personal users; no request content or wallet data.
	var query string
	switch f.Kind {
	case "relations":
		query = `SELECT rr.referred_user_id::text AS id,rr.referrer_user_id::text AS owner,rr.created_at,
 CASE WHEN rr.expires_at>now() THEN 'active' ELSE 'expired' END AS status,
 parent.email AS referrer_email,child.email AS email,rr.expires_at,rr.rate_ppm,rr.hold_days FROM referral_relations rr JOIN users parent ON parent.id=rr.referrer_user_id JOIN users child ON child.id=rr.referred_user_id`
	case "commissions":
		query = `SELECT c.id::text,c.referrer_user_id::text AS owner,c.created_at,
 CASE WHEN c.revoked_at IS NOT NULL THEN 'revoked' WHEN c.exchange_id IS NOT NULL THEN 'redeemed' WHEN c.available_at>now() THEN 'pending' ELSE 'available' END AS status,
 parent.email AS referrer_email,child.email AS email,c.request_id,c.paid_cny_micros,c.reward_cny_micros,c.available_at,c.rate_ppm,c.revoke_note FROM referral_commissions c JOIN users parent ON parent.id=c.referrer_user_id JOIN users child ON child.id=c.referred_user_id`
	case "invitations":
		query = `SELECT i.id::text,i.referrer_user_id::text AS owner,i.created_at,CASE WHEN i.revoked_at IS NULL THEN 'active' ELSE 'disabled' END AS status,u.email,u.email AS referrer_email,i.max_uses,i.used_count FROM invitations i JOIN users u ON u.id=i.referrer_user_id`
	case "recharges":
		query = `SELECT r.id::text,r.user_id::text AS owner,r.created_at,CASE WHEN r.refunded_at IS NULL THEN 'credited' ELSE 'refunded' END AS status,u.email,''::text AS referrer_email,r.payment_reference,r.paid_cny_fen,r.paid_microusd,r.bonus_microusd,r.note,r.refund_note FROM referral_recharges r JOIN users u ON u.id=r.user_id`
	case "exchanges":
		query = `SELECT e.id::text,e.user_id::text AS owner,e.created_at,'redeemed'::text AS status,u.email,''::text AS referrer_email,e.reward_cny_micros,e.credit_microusd,e.exchange_cny_micros FROM referral_exchanges e JOIN users u ON u.id=e.user_id`
	default:
		return result, ErrReferralInput
	}
	// One statement gives count and page from the same MVCC snapshot.
	output := `(to_jsonb(p)-'owner') || jsonb_build_object('user_id',p.owner)`
	if f.Owner != "" {
		if f.Kind != "relations" && f.Kind != "commissions" && f.Kind != "exchanges" {
			return result, ErrReferralDenied
		}
		output = `(to_jsonb(p)-'owner'-'referrer_email'-'email'-'request_id'-'paid_cny_micros') || jsonb_build_object('email',left(split_part(p.email,'@',1),1)||'***@'||split_part(p.email,'@',2))`
	}
	statement := `WITH data AS (` + query + `), filtered AS (SELECT * FROM data WHERE ($1='' OR owner=$1) AND ($2='' OR email ILIKE '%'||$2||'%' OR referrer_email ILIKE '%'||$2||'%') AND ($3='' OR status=$3) AND ($4::timestamptz IS NULL OR created_at >= $4) AND ($5::timestamptz IS NULL OR created_at < $5)), page AS (SELECT * FROM filtered ORDER BY created_at DESC,id DESC LIMIT $6 OFFSET $7) SELECT (SELECT count(*) FROM filtered),COALESCE((SELECT jsonb_agg(` + output + ` ORDER BY p.created_at DESC,p.id DESC) FROM page p),'[]'::jsonb)`
	err := s.pool.QueryRow(ctx, statement, f.Owner, f.Search, f.Status, f.From, f.Until, f.PageSize, (f.Page-1)*f.PageSize).Scan(&result.Total, &result.Items)
	return result, err
}
func (s *Store) ReferralSummary(ctx context.Context, uid string) (json.RawMessage, error) {
	var result json.RawMessage
	err := s.pool.QueryRow(ctx, `SELECT jsonb_build_object('invited_count',(SELECT count(*) FROM referral_relations WHERE referrer_user_id=$1),'pending_cny_micros',COALESCE(sum(reward_cny_micros) FILTER(WHERE revoked_at IS NULL AND exchange_id IS NULL AND available_at>now()),0),'available_cny_micros',COALESCE(sum(reward_cny_micros) FILTER(WHERE revoked_at IS NULL AND exchange_id IS NULL AND available_at<=now()),0),'redeemed_cny_micros',COALESCE(sum(reward_cny_micros) FILTER(WHERE exchange_id IS NOT NULL),0)) FROM referral_commissions WHERE referrer_user_id=$1`, uid).Scan(&result)
	return result, err
}
