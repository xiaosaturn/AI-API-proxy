package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"relay/internal/domain"
)

type OrganizationPage struct {
	Items    []json.RawMessage `json:"items"`
	Total    int64             `json:"total"`
	Page     int               `json:"page"`
	PageSize int               `json:"page_size"`
}
type OrganizationFilter struct {
	Kind, UserID, Status, Search string
	From, To                     *time.Time
	Page, Limit                  int
}

// No caller-provided SQL or unscoped identifiers; every collection fixes tenant
// ownership before user/date filters. Call logs deliberately exclude all bodies.
func (s *Store) OrganizationCollection(ctx context.Context, org string, f OrganizationFilter) (OrganizationPage, error) {
	result := OrganizationPage{Items: []json.RawMessage{}, Page: f.Page, PageSize: f.Limit}
	tx, err := s.organizationTx(ctx, org)
	if err != nil {
		return result, err
	}
	defer rollbackAccounting(tx)
	var from, document, userExpr, statusExpr, searchExpr string
	switch f.Kind {
	case "members":
		from = `organization_members x JOIN users u ON u.id=x.user_id`
		document = `to_jsonb(x)||jsonb_build_object('name',u.name,'email',u.email,'must_change_password',u.must_change_password)`
		userExpr = "x.user_id"
		statusExpr = "x.status"
		searchExpr = "u.name||' '||u.email||' '||x.note"
	case "invitations":
		from = `invitations x`
		document = `jsonb_build_object('id',x.id,'note',x.note,'max_uses',x.max_uses,'used_count',x.used_count,'expires_at',x.expires_at,'revoked_at',x.revoked_at,'created_at',x.created_at)`
		userExpr = "x.created_by"
		statusExpr = "''"
		searchExpr = "x.note"
	case "usage":
		from = `requests x JOIN users u ON u.id=x.user_id`
		document = `to_jsonb(x)||jsonb_build_object('user_name',u.name,'user_email',u.email)`
		userExpr = "x.user_id"
		statusExpr = "x.status"
		searchExpr = "u.name||' '||u.email||' '||x.model"
	case "logs":
		from = `api_call_logs x LEFT JOIN users u ON u.id=x.user_id`
		document = `jsonb_build_object('id',x.id,'user_id',x.user_id,'user_name',u.name,'user_email',u.email,'request_id',x.request_id,'model',x.model,'endpoint',x.endpoint,'http_status',x.http_status,'status',x.status,'error_code',x.error_code,'latency_ms',x.latency_ms,'created_at',x.created_at)`
		userExpr = "x.user_id"
		statusExpr = "x.status"
		searchExpr = "COALESCE(u.name,'')||' '||COALESCE(u.email,'')||' '||x.model"
	case "ledger":
		from = `organization_ledger x LEFT JOIN users u ON u.id=x.user_id`
		document = `to_jsonb(x)||jsonb_build_object('user_name',u.name)`
		userExpr = "x.user_id"
		statusExpr = "''"
		searchExpr = "x.note"
	case "audit":
		from = `organization_audit x LEFT JOIN users u ON u.id=x.actor_id`
		document = `to_jsonb(x)||jsonb_build_object('actor_name',u.name)`
		userExpr = "x.actor_id"
		statusExpr = "''"
		searchExpr = "x.action"
	default:
		return result, ErrOrganizationInput
	}
	condition := fmt.Sprintf(`x.organization_id=$1 AND ($2::uuid IS NULL OR %s=$2) AND ($3::timestamptz IS NULL OR x.created_at>=$3) AND ($4::timestamptz IS NULL OR x.created_at<=$4) AND ($5='' OR %s ILIKE '%%'||$5||'%%') AND ($6='' OR %s=$6)`, userExpr, searchExpr, statusExpr)
	args := []any{org, nullableUUID(f.UserID), f.From, f.To, f.Search, f.Status}
	if err = tx.QueryRow(ctx, `SELECT count(*) FROM `+from+` WHERE `+condition, args...).Scan(&result.Total); err != nil {
		return result, err
	}
	args = append(args, f.Limit, (f.Page-1)*f.Limit)
	order := "x.created_at DESC,x.id DESC"
	if f.Kind == "members" {
		order = "x.created_at DESC,x.user_id DESC"
	}
	rows, err := tx.Query(ctx, `SELECT `+document+` FROM `+from+` WHERE `+condition+` ORDER BY `+order+` LIMIT $7 OFFSET $8`, args...)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		var raw json.RawMessage
		if err = rows.Scan(&raw); err != nil {
			return result, err
		}
		result.Items = append(result.Items, raw)
	}
	return result, rows.Err()
}
func (s *Store) OrganizationSummary(ctx context.Context, org string) (map[string]any, error) {
	tx, err := s.organizationTx(ctx, org)
	if err != nil {
		return nil, err
	}
	defer rollbackAccounting(tx)
	o, err := scanOrganization(tx.QueryRow(ctx, `SELECT `+organizationColumns+` FROM organizations WHERE id=$1`, org))
	if err != nil {
		return nil, err
	}
	var stats json.RawMessage
	err = tx.QueryRow(ctx, `SELECT jsonb_build_object('today_tokens',COALESCE(SUM(input_tokens+output_tokens) FILTER(WHERE status='completed' AND created_at>=date_trunc('day',now())),0),'total_tokens',COALESCE(SUM(input_tokens+output_tokens) FILTER(WHERE status='completed'),0),'today_cost_microusd',COALESCE(SUM(cost_microusd) FILTER(WHERE created_at>=date_trunc('day',now())),0),'total_cost_microusd',COALESCE(SUM(cost_microusd),0),'reserved_microusd',COALESCE(SUM(reserved_microusd) FILTER(WHERE status='reserved'),0),'reconcile_microusd',COALESCE(SUM(reserved_microusd) FILTER(WHERE status='reconcile'),0),'requests',COUNT(*)) FROM requests WHERE organization_id=$1`, org).Scan(&stats)
	if err != nil {
		return nil, err
	}
	var members int64
	if err = tx.QueryRow(ctx, `SELECT count(*) FROM organization_members WHERE organization_id=$1`, org).Scan(&members); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `SELECT jsonb_build_object('user_id',r.user_id,'name',u.name,'tokens',COALESCE(SUM(r.input_tokens+r.output_tokens),0),'cost_microusd',COALESCE(SUM(r.cost_microusd),0)) FROM requests r JOIN users u ON u.id=r.user_id WHERE r.organization_id=$1 AND r.status='completed' GROUP BY r.user_id,u.name ORDER BY SUM(r.cost_microusd) DESC LIMIT 20`, org)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ranking := []json.RawMessage{}
	for rows.Next() {
		var row json.RawMessage
		if err = rows.Scan(&row); err != nil {
			return nil, err
		}
		ranking = append(ranking, row)
	}
	return map[string]any{"organization": o, "stats": stats, "member_count": members, "ranking": ranking}, rows.Err()
}
func (s *Store) CreateOrganizationInvitation(ctx context.Context, org, actor, digest, ciphertext, note string, maxUses int, expires *time.Time) (string, error) {
	tx, err := s.organizationTx(ctx, org)
	if err != nil {
		return "", err
	}
	defer rollbackAccounting(tx)
	if err = assertOrganizationAdmin(ctx, tx, org, actor); err != nil {
		return "", err
	}
	var id string
	err = tx.QueryRow(ctx, `INSERT INTO invitations(organization_id,code_digest,code_ciphertext,note,max_uses,expires_at,created_by) VALUES($1,$2,$3,$4,$5,$6,$7) RETURNING id`, org, digest, ciphertext, note, maxUses, expires, actor).Scan(&id)
	if err != nil {
		return "", err
	}
	if err = organizationAudit(ctx, tx, org, actor, "invitation.create", id, map[string]any{"note": note, "max_uses": maxUses}); err != nil {
		return "", err
	}
	return id, tx.Commit(ctx)
}
func (s *Store) OrganizationInvitation(ctx context.Context, org, id string) (string, error) {
	var ciphertext string
	err := s.pool.QueryRow(ctx, `SELECT code_ciphertext FROM invitations WHERE organization_id=$1 AND id=$2`, org, id).Scan(&ciphertext)
	return ciphertext, err
}
func (s *Store) RevokeOrganizationInvitation(ctx context.Context, org, actor, id string) error {
	tx, err := s.organizationTx(ctx, org)
	if err != nil {
		return err
	}
	defer rollbackAccounting(tx)
	if err = assertOrganizationAdmin(ctx, tx, org, actor); err != nil {
		return err
	}
	result, err := tx.Exec(ctx, `UPDATE invitations SET revoked_at=COALESCE(revoked_at,now()) WHERE organization_id=$1 AND id=$2`, org, id)
	if err != nil {
		return err
	}
	if result.RowsAffected() != 1 {
		return ErrNotFound
	}
	if err = organizationAudit(ctx, tx, org, actor, "invitation.revoke", id, map[string]any{}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
func (s *Store) applyOrganizationPrice(ctx context.Context, user string, p *domain.ModelPrice) error {
	var org string
	if err := s.pool.QueryRow(ctx, `SELECT COALESCE(organization_id::text,'') FROM users WHERE id=$1`, user).Scan(&org); err != nil {
		return err
	}
	if org == "" {
		return nil
	}
	company, err := s.Organization(ctx, org)
	if err != nil {
		return err
	}
	// Do not inherit a personal per-user override for corporate traffic.
	if company.MultiplierPPM != nil {
		p.MultiplierPPM = *company.MultiplierPPM
	} else {
		err = s.pool.QueryRow(ctx, `SELECT multiplier_ppm FROM model_prices WHERE id=$1`, p.ID).Scan(&p.MultiplierPPM)
	}
	return err
}
