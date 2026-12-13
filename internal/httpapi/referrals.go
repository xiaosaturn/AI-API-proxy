package httpapi

import (
	"errors"
	"log/slog"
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

func (s *Server) requirePersonalReferral(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u := currentUser(r)
		if u.Role != "user" || u.Status != "active" || u.OrganizationID != "" {
			writeError(w, 403, "referral_denied", postgres.ErrReferralDenied.Error())
			return
		}
		next.ServeHTTP(w, r)
	})
}
func referralError(w http.ResponseWriter, r *http.Request, err error) {
	status, code, message := 500, "server_error", "邀请奖励操作失败，请联系管理员"
	switch {
	case errors.Is(err, postgres.ErrReferralDenied):
		status, code, message = 403, "referral_denied", err.Error()
	case errors.Is(err, postgres.ErrReferralInput):
		status, code, message = 400, "invalid_request", err.Error()
	case errors.Is(err, pgx.ErrNoRows), errors.Is(err, postgres.ErrNotFound):
		status, code, message = 404, "not_found", "记录不存在"
	case errors.Is(err, postgres.ErrReferralReward), errors.Is(err, postgres.ErrReferralUnavailable), errors.Is(err, postgres.ErrReferralRefund), errors.Is(err, postgres.ErrReferralRedeemed):
		status, code, message = 409, "referral_conflict", err.Error()
	default:
		var p *pgconn.PgError
		if errors.As(err, &p) {
			if p.Code == "23505" {
				status, code, message = 409, "duplicate_record", "支付流水号已登记，请先查询已有充值，勿重复入账"
			} else if p.Code == "22P02" {
				status, code, message = 400, "invalid_request", "记录 ID 或参数格式不正确"
			}
		}
	}
	if status == 500 {
		slog.ErrorContext(r.Context(), "referral operation failed", "path", r.URL.Path, "error", err)
	}
	writeError(w, status, code, message)
}
func (s *Server) referralOverview(w http.ResponseWriter, r *http.Request) {
	rules, err := s.store.ReferralSettings(r.Context())
	if err != nil {
		referralError(w, r, err)
		return
	}
	if currentUser(r).Role == "admin" {
		writeJSON(w, 200, map[string]any{"settings": rules})
		return
	}
	invitation, err := s.store.ReferralInvitation(r.Context(), currentUser(r).ID)
	if err != nil {
		referralError(w, r, err)
		return
	}
	if invitation.Ciphertext != "" {
		invitation.Code, err = s.cipher.Decrypt(invitation.Ciphertext)
		if err != nil {
			referralError(w, r, err)
			return
		}
	}
	summary, err := s.store.ReferralSummary(r.Context(), currentUser(r).ID)
	if err != nil {
		referralError(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]any{"settings": rules, "invitation": invitation, "summary": summary})
}
func (s *Server) referralCreateInvite(w http.ResponseWriter, r *http.Request) {
	code, err := security.NewInviteCode()
	if err != nil {
		referralError(w, r, err)
		return
	}
	code = "ref_" + code
	encrypted, err := s.cipher.Encrypt(code)
	if err != nil {
		referralError(w, r, err)
		return
	}
	if err = s.store.CreateReferralInvitation(r.Context(), currentUser(r).ID, security.Digest(s.cfg.KeyHashSecret, code), encrypted); err != nil {
		referralError(w, r, err)
		return
	}
	s.referralOverview(w, r)
}
func (s *Server) referralExchange(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Key string `json:"idempotency_key"`
	}
	if err := decodeJSON(w, r, &input, 4096); err != nil {
		writeError(w, 400, "invalid_request", err.Error())
		return
	}
	result, err := s.store.ExchangeReferralReward(r.Context(), currentUser(r).ID, input.Key)
	if err != nil {
		referralError(w, r, err)
		return
	}
	writeJSON(w, 200, result)
}
func (s *Server) referralUpdateSettings(w http.ResponseWriter, r *http.Request) {
	var input postgres.ReferralSettings
	if err := decodeJSON(w, r, &input, 8192); err != nil {
		writeError(w, 400, "invalid_request", err.Error())
		return
	}
	if err := s.store.UpdateReferralSettings(r.Context(), currentUser(r).ID, input); err != nil {
		referralError(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]any{"settings": input})
}
func (s *Server) referralUpdateInvite(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Quota   int  `json:"max_uses"`
		Enabled bool `json:"enabled"`
	}
	if err := decodeJSON(w, r, &input, 4096); err != nil {
		writeError(w, 400, "invalid_request", err.Error())
		return
	}
	if err := s.store.UpdateReferralInvitation(r.Context(), currentUser(r).ID, chi.URLParam(r, "userID"), input.Quota, input.Enabled); err != nil {
		referralError(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}
func (s *Server) referralRecharge(w http.ResponseWriter, r *http.Request) {
	var input postgres.ReferralRecharge
	if err := decodeJSON(w, r, &input, 8192); err != nil {
		writeError(w, 400, "invalid_request", err.Error())
		return
	}
	id, err := s.store.CreateReferralRecharge(r.Context(), currentUser(r).ID, input)
	if err != nil {
		referralError(w, r, err)
		return
	}
	writeJSON(w, 201, map[string]string{"id": id})
}
func (s *Server) referralRevoke(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Note string `json:"note"`
	}
	if err := decodeJSON(w, r, &input, 4096); err != nil {
		writeError(w, 400, "invalid_request", err.Error())
		return
	}
	var err error
	if chi.URLParam(r, "collection") == "recharges" {
		err = s.store.RefundReferralRecharge(r.Context(), currentUser(r).ID, chi.URLParam(r, "id"), input.Note)
	} else if chi.URLParam(r, "collection") == "commissions" {
		err = s.store.RevokeReferralCommission(r.Context(), currentUser(r).ID, chi.URLParam(r, "id"), input.Note)
	} else {
		err = postgres.ErrReferralInput
	}
	if err != nil {
		referralError(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}
func (s *Server) referralList(w http.ResponseWriter, r *http.Request) {
	f := postgres.ReferralFilter{Kind: chi.URLParam(r, "collection"), Page: 1, PageSize: 20, Search: strings.TrimSpace(r.URL.Query().Get("search")), Status: r.URL.Query().Get("status")}
	if currentUser(r).Role != "admin" {
		f.Owner = currentUser(r).ID
		f.Search = ""
	}
	if len(f.Search) > 200 || len(f.Status) > 30 {
		referralError(w, r, postgres.ErrReferralInput)
		return
	}
	for name, dest := range map[string]*int{"page": &f.Page, "page_size": &f.PageSize} {
		if v := r.URL.Query().Get(name); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil {
				referralError(w, r, postgres.ErrReferralInput)
				return
			}
			*dest = n
		}
	}
	for name, dest := range map[string]**time.Time{"from": &f.From, "until": &f.Until} {
		if v := r.URL.Query().Get(name); v != "" {
			t, err := time.Parse(time.RFC3339, v)
			if err != nil {
				referralError(w, r, postgres.ErrReferralInput)
				return
			}
			*dest = &t
		}
	}
	if f.From != nil && f.Until != nil && !f.Until.After(*f.From) {
		referralError(w, r, postgres.ErrReferralInput)
		return
	}
	data, err := s.store.ReferralList(r.Context(), f)
	if err != nil {
		referralError(w, r, err)
		return
	}
	writeJSON(w, 200, data)
}
