package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"relay/internal/domain"
)

var ErrOrganizationDenied = errors.New("organization access denied")
var ErrEmployeeLimit = errors.New("employee spending limit exceeded")
var ErrOrganizationInput = errors.New("invalid organization input")

func organizationScope(ctx context.Context, tx pgx.Tx, id string) error {
	_, err := tx.Exec(ctx, `SELECT set_config('relay.organization_id',$1,true),set_config('relay.platform_scope',$2,true)`, id, map[bool]string{true: "on", false: "off"}[id == ""])
	return err
}
func (s *Store) organizationTx(ctx context.Context, id string) (pgx.Tx, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	if err = organizationScope(ctx, tx, id); err != nil {
		rollbackAccounting(tx)
		return nil, err
	}
	return tx, nil
}
func organizationAudit(ctx context.Context, tx pgx.Tx, org, actor, action, target string, metadata any) error {
	body, err := json.Marshal(metadata)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO organization_audit(organization_id,actor_id,action,target_id,metadata) VALUES($1,$2,$3,$4,$5)`, org, actor, action, target, body)
	return err
}

const organizationColumns = `id,name,contact,status,balance_microusd,multiplier_ppm,model_allowlist,created_at`

func scanOrganization(row pgx.Row) (domain.Organization, error) {
	var o domain.Organization
	err := row.Scan(&o.ID, &o.Name, &o.Contact, &o.Status, &o.BalanceMicrousd, &o.MultiplierPPM, &o.ModelAllowlist, &o.CreatedAt)
	return o, err
}
func (s *Store) Organization(ctx context.Context, id string) (domain.Organization, error) {
	tx, err := s.organizationTx(ctx, id)
	if err != nil {
		return domain.Organization{}, err
	}
	defer rollbackAccounting(tx)
	return scanOrganization(tx.QueryRow(ctx, `SELECT `+organizationColumns+` FROM organizations WHERE id=$1`, id))
}
func (s *Store) ListOrganizations(ctx context.Context, limit, offset int) ([]domain.Organization, int64, error) {
	tx, err := s.organizationTx(ctx, "")
	if err != nil {
		return nil, 0, err
	}
	defer rollbackAccounting(tx)
	var total int64
	if err = tx.QueryRow(ctx, `SELECT count(*) FROM organizations`).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := tx.Query(ctx, `SELECT `+organizationColumns+` FROM organizations ORDER BY created_at DESC,id DESC LIMIT $1 OFFSET $2`, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []domain.Organization{}
	for rows.Next() {
		o, e := scanOrganization(rows)
		if e != nil {
			return nil, 0, e
		}
		out = append(out, o)
	}
	return out, total, rows.Err()
}

type OrganizationCreate struct {
	Name, Contact, Email, AdminName, PasswordHash string
	InitialCredit                                 int64
	MultiplierPPM                                 *int64
	Models                                        []string
	Key                                           APIKeyMaterial
}

func (s *Store) CreateOrganization(ctx context.Context, actor string, in OrganizationCreate) (domain.Organization, error) {
	tx, err := s.organizationTx(ctx, "")
	if err != nil {
		return domain.Organization{}, err
	}
	defer rollbackAccounting(tx)
	if in.Models == nil {
		in.Models = []string{}
	}
	o, err := scanOrganization(tx.QueryRow(ctx, `INSERT INTO organizations(name,contact,balance_microusd,multiplier_ppm,model_allowlist) VALUES($1,$2,$3,$4,$5) RETURNING `+organizationColumns, in.Name, in.Contact, in.InitialCredit, in.MultiplierPPM, in.Models))
	if err != nil {
		return o, err
	}
	uid, err := createOrganizationUser(ctx, tx, o.ID, "admin", in.Email, in.AdminName, in.PasswordHash, true, in.Key)
	if err != nil {
		return o, err
	}
	if _, err = tx.Exec(ctx, `UPDATE organization_members SET spending_limit_microusd=$2 WHERE user_id=$1`, uid, in.InitialCredit); err != nil {
		return o, err
	}
	if in.InitialCredit > 0 {
		if _, err = tx.Exec(ctx, `INSERT INTO organization_ledger(organization_id,amount_microusd,balance_after_microusd,kind,note,created_by) VALUES($1,$2,$2,'credit','公司初始额度',$3)`, o.ID, in.InitialCredit, actor); err != nil {
			return o, err
		}
	}
	if err = organizationAudit(ctx, tx, o.ID, actor, "organization.create", o.ID, map[string]any{"admin_user_id": uid, "initial_credit_microusd": in.InitialCredit}); err != nil {
		return o, err
	}
	return o, tx.Commit(ctx)
}
func createOrganizationUser(ctx context.Context, tx pgx.Tx, org, role, email, name, hash string, mustChange bool, key APIKeyMaterial) (string, error) {
	var id string
	err := tx.QueryRow(ctx, `INSERT INTO users(email,name,password_hash,organization_id,must_change_password) VALUES($1,$2,$3,$4,$5) RETURNING id`, email, name, hash, org, mustChange).Scan(&id)
	if err != nil {
		return "", err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO wallet_accounts(user_id) VALUES($1)`, id); err != nil {
		return "", err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO organization_members(organization_id,user_id,role) VALUES($1,$2,$3)`, org, id, role); err != nil {
		return "", err
	}
	_, err = tx.Exec(ctx, `INSERT INTO api_keys(user_id,name,key_digest,key_prefix,key_suffix,key_ciphertext) VALUES($1,'公司默认密钥',$2,$3,$4,$5)`, id, key.Digest, key.Prefix, key.Suffix, key.Ciphertext)
	return id, err
}

const memberColumns = `m.organization_id,o.name,o.status,m.user_id,u.name,u.email,m.role,m.status,m.spending_limit_microusd,m.spent_microusd,m.reserved_microusd,m.model_allowlist,o.model_allowlist,m.note,u.must_change_password,o.balance_microusd`

func scanMember(row pgx.Row) (domain.OrganizationMember, error) {
	var m domain.OrganizationMember
	var companyBalance int64
	err := row.Scan(&m.OrganizationID, &m.OrganizationName, &m.OrganizationStatus, &m.UserID, &m.Name, &m.Email, &m.Role, &m.Status, &m.SpendingLimitMicrousd, &m.SpentMicrousd, &m.ReservedMicrousd, &m.ModelAllowlist, &m.OrganizationModels, &m.Note, &m.MustChangePassword, &companyBalance)
	m.AvailableMicrousd = max(0, min(companyBalance, m.SpendingLimitMicrousd-m.SpentMicrousd-m.ReservedMicrousd))
	return m, err
}
func (s *Store) OrganizationMemberForUser(ctx context.Context, uid string) (*domain.OrganizationMember, error) {
	var org string
	if err := s.pool.QueryRow(ctx, `SELECT COALESCE(organization_id::text,'') FROM users WHERE id=$1`, uid).Scan(&org); err != nil {
		return nil, err
	}
	if org == "" {
		return nil, nil
	}
	tx, err := s.organizationTx(ctx, org)
	if err != nil {
		return nil, err
	}
	defer rollbackAccounting(tx)
	m, err := scanMember(tx.QueryRow(ctx, `SELECT `+memberColumns+` FROM organization_members m JOIN users u ON u.id=m.user_id JOIN organizations o ON o.id=m.organization_id WHERE m.organization_id=$1 AND m.user_id=$2`, org, uid))
	if err != nil {
		return nil, err
	}
	return &m, nil
}
func (s *Store) hydrateOrganizationUser(ctx context.Context, user *domain.User) error {
	m, err := s.OrganizationMemberForUser(ctx, user.ID)
	if err != nil {
		return err
	}
	user.Organization = m
	if m != nil {
		user.MustChangePassword = m.MustChangePassword
		user.BalanceMicrousd = m.AvailableMicrousd
	}
	return nil
}
func assertOrganizationAdmin(ctx context.Context, tx pgx.Tx, org, actor string) error {
	// Serialize management mutations with wallet/status and ownership changes.
	if _, err := tx.Exec(ctx, `SELECT id FROM organizations WHERE id=$1 FOR UPDATE`, org); err != nil {
		return err
	}
	var ok bool
	err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM organization_members m JOIN organizations o ON o.id=m.organization_id JOIN users u ON u.id=m.user_id WHERE m.organization_id=$1 AND m.user_id=$2 AND m.role='admin' AND m.status='active' AND o.status='active' AND u.status='active' AND NOT u.must_change_password)`, org, actor).Scan(&ok)
	if err != nil {
		return err
	}
	if !ok {
		return ErrOrganizationDenied
	}
	return nil
}
func (s *Store) UpdateOrganization(ctx context.Context, actor, org, name, contact, status string, multiplier *int64, models []string) error {
	tx, err := s.organizationTx(ctx, org)
	if err != nil {
		return err
	}
	defer rollbackAccounting(tx)
	if models == nil {
		models = []string{}
	}
	tag, err := tx.Exec(ctx, `UPDATE organizations SET name=$2,contact=$3,status=$4,multiplier_ppm=$5,model_allowlist=$6 WHERE id=$1`, org, name, contact, status, multiplier, models)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrNotFound
	}
	if err = organizationAudit(ctx, tx, org, actor, "organization.update", org, map[string]any{"name": name, "status": status, "multiplier_ppm": multiplier, "model_allowlist": models}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
func (s *Store) CreditOrganization(ctx context.Context, actor, org string, amount int64, note string) (int64, error) {
	tx, err := s.organizationTx(ctx, org)
	if err != nil {
		return 0, err
	}
	defer rollbackAccounting(tx)
	var balance int64
	if err = tx.QueryRow(ctx, `SELECT balance_microusd FROM organizations WHERE id=$1 FOR UPDATE`, org).Scan(&balance); err != nil {
		return 0, err
	}
	if amount < 0 && balance < -amount {
		return 0, ErrInsufficientBalance
	}
	if amount > 0 && balance > math.MaxInt64-amount {
		return 0, ErrOrganizationInput
	}
	balance += amount
	if _, err = tx.Exec(ctx, `UPDATE organizations SET balance_microusd=$2 WHERE id=$1`, org, balance); err != nil {
		return 0, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO organization_ledger(organization_id,amount_microusd,balance_after_microusd,kind,note,created_by) VALUES($1,$2,$3,'credit',$4,$5)`, org, amount, balance, note, actor); err != nil {
		return 0, err
	}
	if err = organizationAudit(ctx, tx, org, actor, "organization.credit", org, map[string]any{"amount_microusd": amount, "note": note}); err != nil {
		return 0, err
	}
	return balance, tx.Commit(ctx)
}
func (s *Store) UpdateOrganizationMember(ctx context.Context, org, actor, uid, status, note string, limit int64, models []string) error {
	tx, err := s.organizationTx(ctx, org)
	if err != nil {
		return err
	}
	defer rollbackAccounting(tx)
	if err = assertOrganizationAdmin(ctx, tx, org, actor); err != nil {
		return err
	}
	if uid == actor && status != "active" {
		return ErrOrganizationDenied
	}
	if models == nil {
		models = []string{}
	}
	var orgModels []string
	if err = tx.QueryRow(ctx, `SELECT model_allowlist FROM organizations WHERE id=$1 FOR UPDATE`, org).Scan(&orgModels); err != nil {
		return err
	}
	if len(orgModels) > 0 {
		for _, m := range models {
			if !slices.Contains(orgModels, m) {
				return ErrOrganizationInput
			}
		}
	}
	tag, err := tx.Exec(ctx, `UPDATE organization_members SET status=$3,note=$4,spending_limit_microusd=$5,model_allowlist=$6 WHERE organization_id=$1 AND user_id=$2 AND spent_microusd+reserved_microusd<=$5`, org, uid, status, note, limit, models)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrEmployeeLimit
	}
	if err = organizationAudit(ctx, tx, org, actor, "member.update", uid, map[string]any{"status": status, "note": note, "spending_limit_microusd": limit, "models": models}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
func (s *Store) OrganizationMemberAction(ctx context.Context, org, actor, uid, action, passwordHash string) error {
	tx, err := s.organizationTx(ctx, org)
	if err != nil {
		return err
	}
	defer rollbackAccounting(tx)
	if err = assertOrganizationAdmin(ctx, tx, org, actor); err != nil {
		return err
	}
	if uid == actor {
		return ErrOrganizationDenied
	}
	var role string
	if err = tx.QueryRow(ctx, `SELECT role FROM organization_members WHERE organization_id=$1 AND user_id=$2 FOR UPDATE`, org, uid).Scan(&role); err != nil {
		return ErrNotFound
	}
	if role != "employee" {
		return ErrOrganizationDenied
	}
	switch action {
	case "password":
		if _, err = tx.Exec(ctx, `UPDATE users SET password_hash=$2,must_change_password=true,updated_at=now() WHERE id=$1 AND organization_id=$3`, uid, passwordHash, org); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `DELETE FROM sessions WHERE user_id=$1`, uid); err != nil {
			return err
		}
	case "revoke_keys":
		if _, err = tx.Exec(ctx, `UPDATE api_keys SET status='revoked',revoked_at=now() WHERE user_id=$1 AND organization_id=$2 AND status='active'`, uid, org); err != nil {
			return err
		}
	default:
		return ErrOrganizationInput
	}
	if err = organizationAudit(ctx, tx, org, actor, "member."+action, uid, map[string]any{}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
func (s *Store) ChangeOwnPassword(ctx context.Context, uid, oldHash, newHash string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer rollbackAccounting(tx)
	tag, err := tx.Exec(ctx, `UPDATE users SET password_hash=$3,must_change_password=false,updated_at=now() WHERE id=$1 AND password_hash=$2`, uid, oldHash, newHash)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrOrganizationDenied
	}
	if _, err = tx.Exec(ctx, `DELETE FROM sessions WHERE user_id=$1`, uid); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO audit_logs(actor_user_id,action,target_type,target_id,metadata) VALUES($1,'user.password_change','user',$2,'{}')`, uid, uid); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// Only platform routes call this. Existing identities never move between tenants.
func (s *Store) AppointOrganizationAdmin(ctx context.Context, actor, org, uid string) error {
	tx, err := s.organizationTx(ctx, org)
	if err != nil {
		return err
	}
	defer rollbackAccounting(tx)
	var platform bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE id=$1 AND role='admin' AND status='active' AND organization_id IS NULL)`, actor).Scan(&platform); err != nil {
		return err
	}
	if !platform {
		return ErrOrganizationDenied
	}
	if _, err = tx.Exec(ctx, `SELECT id FROM organizations WHERE id=$1 FOR UPDATE`, org); err != nil {
		return err
	}
	var eligible bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM organization_members m JOIN users u ON u.id=m.user_id WHERE m.organization_id=$1 AND m.user_id=$2 AND m.status='active' AND u.status='active')`, org, uid).Scan(&eligible); err != nil {
		return err
	}
	if !eligible {
		return ErrNotFound
	}
	if _, err = tx.Exec(ctx, `UPDATE organization_members SET role='employee' WHERE organization_id=$1 AND role='admin'`, org); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `UPDATE organization_members SET role='admin' WHERE organization_id=$1 AND user_id=$2`, org, uid); err != nil {
		return err
	}
	if err = organizationAudit(ctx, tx, org, actor, "organization.admin_appoint", uid, map[string]any{}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
func validOrganizationModels(models []string) bool {
	if len(models) > 100 {
		return false
	}
	for _, m := range models {
		if strings.TrimSpace(m) == "" || len(m) > 120 {
			return false
		}
	}
	return true
}
