package httpapi

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"relay/internal/security"
	"relay/internal/store/postgres"
)

func organizationError(w http.ResponseWriter, err error) {
	var pg *pgconn.PgError
	switch {
	case errors.Is(err, postgres.ErrOrganizationDenied):
		writeError(w, 403, "organization_forbidden", "没有公司管理权限，或公司/账号已被禁用")
	case errors.Is(err, postgres.ErrEmployeeLimit):
		writeError(w, 409, "employee_limit_exceeded", "员工限额不足，或新上限低于已消费及处理中、待核对的预留金额")
	case errors.Is(err, postgres.ErrInsufficientBalance):
		writeError(w, 409, "insufficient_balance", "公司可用余额不足")
	case errors.Is(err, postgres.ErrNotFound), errors.Is(err, pgx.ErrNoRows):
		writeError(w, 404, "not_found", "记录不存在或不属于本公司")
	case errors.Is(err, postgres.ErrOrganizationInput):
		writeError(w, 400, "invalid_request", "公司参数不正确")
	case errors.As(err, &pg) && pg.Code == "23505":
		writeError(w, 409, "already_exists", "邮箱或记录已存在；不能接管现有个人账号")
	case errors.As(err, &pg) && pg.Code == "22P02":
		writeError(w, 400, "invalid_request", "标识格式不正确")
	default:
		writeError(w, 500, "server_error", "公司操作失败，请稍后重试")
	}
}
func (s *Server) requireOrganizationAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u := currentUser(r)
		m := u.Organization
		if u.Status != "active" || m == nil || m.Role != "admin" || m.Status != "active" || m.OrganizationStatus != "active" || u.MustChangePassword {
			organizationError(w, postgres.ErrOrganizationDenied)
			return
		}
		next.ServeHTTP(w, r)
	})
}
func organizationPagination(r *http.Request) (int, int) {
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	return max(1, min(page, 10000)), max(1, min(map[bool]int{true: 20, false: limit}[limit == 0], 100))
}
func (s *Server) listOrganizations(w http.ResponseWriter, r *http.Request) {
	page, limit := organizationPagination(r)
	items, total, err := s.store.ListOrganizations(r.Context(), limit, (page-1)*limit)
	if err != nil {
		organizationError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"items": items, "total": total, "page": page, "page_size": limit})
}

type organizationInput struct {
	Name          string   `json:"name"`
	Contact       string   `json:"contact"`
	Status        string   `json:"status"`
	Email         string   `json:"email"`
	AdminName     string   `json:"admin_name"`
	Password      string   `json:"password"`
	InitialCredit int64    `json:"initial_credit_microusd"`
	MultiplierPPM *int64   `json:"multiplier_ppm"`
	Models        []string `json:"model_allowlist"`
}

func validCompanyInput(in organizationInput) bool {
	if len(strings.TrimSpace(in.Name)) < 2 || len(in.Name) > 120 || len(in.Contact) > 200 || len(in.Models) > 100 || in.InitialCredit < 0 || in.InitialCredit > 100_000_000_000 {
		return false
	}
	if in.MultiplierPPM != nil && (*in.MultiplierPPM < 1 || *in.MultiplierPPM > 100_000_000) {
		return false
	}
	for _, m := range in.Models {
		if strings.TrimSpace(m) == "" || len(m) > 120 {
			return false
		}
	}
	return true
}
func (s *Server) enterpriseKey() (postgres.APIKeyMaterial, error) {
	raw, prefix, suffix, err := security.NewAPIKey()
	if err != nil {
		return postgres.APIKeyMaterial{}, err
	}
	cipher, err := s.cipher.Encrypt(raw)
	return postgres.APIKeyMaterial{Digest: security.Digest(s.cfg.KeyHashSecret, raw), Prefix: prefix, Suffix: suffix, Ciphertext: cipher}, err
}
func (s *Server) createOrganization(w http.ResponseWriter, r *http.Request) {
	var in organizationInput
	if err := decodeJSON(w, r, &in, 32<<10); err != nil {
		writeError(w, 400, "invalid_request", err.Error())
		return
	}
	in.Email = strings.ToLower(strings.TrimSpace(in.Email))
	if !validCompanyInput(in) || !validEmail(in.Email) || len(strings.TrimSpace(in.AdminName)) < 2 || len(in.AdminName) > 80 {
		organizationError(w, postgres.ErrOrganizationInput)
		return
	}
	hash, err := security.HashPassword(in.Password)
	if err != nil {
		writeError(w, 400, "weak_password", "密码需要 12–256 个字符")
		return
	}
	key, err := s.enterpriseKey()
	if err != nil {
		organizationError(w, err)
		return
	}
	org, err := s.store.CreateOrganization(r.Context(), currentUser(r).ID, postgres.OrganizationCreate{Name: strings.TrimSpace(in.Name), Contact: in.Contact, Email: in.Email, AdminName: in.AdminName, PasswordHash: hash, InitialCredit: in.InitialCredit, MultiplierPPM: in.MultiplierPPM, Models: in.Models, Key: key})
	if err != nil {
		organizationError(w, err)
		return
	}
	writeJSON(w, 201, org)
}
func (s *Server) updateOrganization(w http.ResponseWriter, r *http.Request) {
	var in organizationInput
	if err := decodeJSON(w, r, &in, 32<<10); err != nil {
		writeError(w, 400, "invalid_request", err.Error())
		return
	}
	if !validCompanyInput(in) || (in.Status != "active" && in.Status != "disabled") {
		organizationError(w, postgres.ErrOrganizationInput)
		return
	}
	err := s.store.UpdateOrganization(r.Context(), currentUser(r).ID, chi.URLParam(r, "organizationID"), in.Name, in.Contact, in.Status, in.MultiplierPPM, in.Models)
	if err != nil {
		organizationError(w, err)
		return
	}
	w.WriteHeader(204)
}
func (s *Server) creditOrganization(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Amount int64  `json:"amount_microusd"`
		Note   string `json:"note"`
	}
	if err := decodeJSON(w, r, &in, 16<<10); err != nil {
		writeError(w, 400, "invalid_request", err.Error())
		return
	}
	if in.Amount == 0 || in.Amount > 100_000_000_000 || in.Amount < -100_000_000_000 || len(strings.TrimSpace(in.Note)) < 3 || len(in.Note) > 200 {
		organizationError(w, postgres.ErrOrganizationInput)
		return
	}
	balance, err := s.store.CreditOrganization(r.Context(), currentUser(r).ID, chi.URLParam(r, "organizationID"), in.Amount, in.Note)
	if err != nil {
		organizationError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"balance_microusd": balance})
}
func (s *Server) enterpriseSummary(w http.ResponseWriter, r *http.Request) {
	data, err := s.store.OrganizationSummary(r.Context(), organizationForRequest(r))
	if err != nil {
		organizationError(w, err)
		return
	}
	writeJSON(w, 200, data)
}
func (s *Server) enterpriseCollection(w http.ResponseWriter, r *http.Request) {
	page, limit := organizationPagination(r)
	q := r.URL.Query()
	f := postgres.OrganizationFilter{Kind: chi.URLParam(r, "collection"), UserID: q.Get("user_id"), Status: q.Get("status"), Search: strings.TrimSpace(q.Get("search")), Page: page, Limit: limit}
	if len(f.Search) > 120 || len(f.Status) > 30 {
		organizationError(w, postgres.ErrOrganizationInput)
		return
	}
	for name, ptr := range map[string]**time.Time{"from": &f.From, "to": &f.To} {
		if raw := q.Get(name); raw != "" {
			value, err := time.Parse(time.RFC3339, raw)
			if err != nil {
				organizationError(w, postgres.ErrOrganizationInput)
				return
			}
			*ptr = &value
		}
	}
	if f.From != nil && f.To != nil && f.From.After(*f.To) {
		organizationError(w, postgres.ErrOrganizationInput)
		return
	}
	data, err := s.store.OrganizationCollection(r.Context(), organizationForRequest(r), f)
	if err != nil {
		organizationError(w, err)
		return
	}
	writeJSON(w, 200, data)
}
func organizationForRequest(r *http.Request) string {
	u := currentUser(r)
	if u.Role == "admin" {
		return chi.URLParam(r, "organizationID")
	}
	if u.Organization != nil {
		return u.Organization.OrganizationID
	}
	return "00000000-0000-0000-0000-000000000000"
}
func (s *Server) appointOrganizationAdmin(w http.ResponseWriter, r *http.Request) {
	var in struct {
		UserID string `json:"user_id"`
	}
	if err := decodeJSON(w, r, &in, 4096); err != nil {
		writeError(w, 400, "invalid_request", err.Error())
		return
	}
	if err := s.store.AppointOrganizationAdmin(r.Context(), currentUser(r).ID, chi.URLParam(r, "organizationID"), in.UserID); err != nil {
		organizationError(w, err)
		return
	}
	w.WriteHeader(204)
}
func (s *Server) enterpriseUpdateMember(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Status string   `json:"status"`
		Note   string   `json:"note"`
		Limit  int64    `json:"spending_limit_microusd"`
		Models []string `json:"model_allowlist"`
	}
	if err := decodeJSON(w, r, &in, 16<<10); err != nil {
		writeError(w, 400, "invalid_request", err.Error())
		return
	}
	if (in.Status != "active" && in.Status != "disabled") || in.Limit < 0 || in.Limit > 100_000_000_000 || len(in.Note) > 1000 || len(in.Models) > 100 {
		organizationError(w, postgres.ErrOrganizationInput)
		return
	}
	for _, m := range in.Models {
		if len(m) > 120 || strings.TrimSpace(m) == "" {
			organizationError(w, postgres.ErrOrganizationInput)
			return
		}
	}
	u := currentUser(r)
	err := s.store.UpdateOrganizationMember(r.Context(), u.Organization.OrganizationID, u.ID, chi.URLParam(r, "userID"), in.Status, in.Note, in.Limit, in.Models)
	if err != nil {
		organizationError(w, err)
		return
	}
	w.WriteHeader(204)
}
func (s *Server) enterpriseMemberAction(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Password string `json:"password"`
	}
	if err := decodeJSON(w, r, &in, 16<<10); err != nil {
		writeError(w, 400, "invalid_request", err.Error())
		return
	}
	action := chi.URLParam(r, "action")
	hash := ""
	var err error
	if action == "password" {
		hash, err = security.HashPassword(in.Password)
		if err != nil {
			writeError(w, 400, "weak_password", "密码需要 12–256 个字符")
			return
		}
	}
	u := currentUser(r)
	err = s.store.OrganizationMemberAction(r.Context(), u.Organization.OrganizationID, u.ID, chi.URLParam(r, "userID"), action, hash)
	if err != nil {
		organizationError(w, err)
		return
	}
	w.WriteHeader(204)
}
func (s *Server) enterpriseCreateInvitation(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Note    string     `json:"note"`
		MaxUses int        `json:"max_uses"`
		Expires *time.Time `json:"expires_at"`
	}
	if err := decodeJSON(w, r, &in, 16<<10); err != nil {
		writeError(w, 400, "invalid_request", err.Error())
		return
	}
	if in.MaxUses < 1 || in.MaxUses > 10000 || len(in.Note) > 200 || in.Expires != nil && !in.Expires.After(time.Now()) {
		organizationError(w, postgres.ErrOrganizationInput)
		return
	}
	raw, err := security.NewSessionToken()
	if err != nil {
		organizationError(w, err)
		return
	}
	raw = "org_inv_" + raw
	encrypted, err := s.cipher.Encrypt(raw)
	if err != nil {
		organizationError(w, err)
		return
	}
	u := currentUser(r)
	id, err := s.store.CreateOrganizationInvitation(r.Context(), u.Organization.OrganizationID, u.ID, security.Digest(s.cfg.KeyHashSecret, raw), encrypted, in.Note, in.MaxUses, in.Expires)
	if err != nil {
		organizationError(w, err)
		return
	}
	writeJSON(w, 201, map[string]any{"id": id, "code": raw})
}
func (s *Server) enterpriseInvitation(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	id := chi.URLParam(r, "invitationID")
	if r.Method == http.MethodDelete {
		err := s.store.RevokeOrganizationInvitation(r.Context(), u.Organization.OrganizationID, u.ID, id)
		if err != nil {
			organizationError(w, err)
			return
		}
		w.WriteHeader(204)
		return
	}
	encrypted, err := s.store.OrganizationInvitation(r.Context(), u.Organization.OrganizationID, id)
	if err != nil {
		organizationError(w, err)
		return
	}
	raw, err := s.cipher.Decrypt(encrypted)
	if err != nil {
		organizationError(w, err)
		return
	}
	writeJSON(w, 200, map[string]string{"code": raw})
}
func (s *Server) changeOwnPassword(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Old string `json:"old_password"`
		New string `json:"new_password"`
	}
	if err := decodeJSON(w, r, &in, 16<<10); err != nil {
		writeError(w, 400, "invalid_request", err.Error())
		return
	}
	u := currentUser(r)
	auth, err := s.store.FindAuthUser(r.Context(), u.Email)
	if err != nil || !security.VerifyPassword(auth.PasswordHash, in.Old) {
		writeError(w, 400, "invalid_password", "当前密码不正确")
		return
	}
	if in.Old == in.New {
		writeError(w, 400, "invalid_password", "新密码不能与当前密码相同")
		return
	}
	hash, err := security.HashPassword(in.New)
	if err != nil {
		writeError(w, 400, "weak_password", "新密码需要 12–256 个字符")
		return
	}
	if err = s.store.ChangeOwnPassword(r.Context(), u.ID, auth.PasswordHash, hash); err != nil {
		organizationError(w, err)
		return
	}
	s.clearAuthCookies(w)
	w.WriteHeader(204)
}
