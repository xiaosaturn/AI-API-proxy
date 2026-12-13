package httpapi

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"

	"relay/internal/security"
	"relay/internal/store/postgres"
)

func (s *Server) myOrders(w http.ResponseWriter, r *http.Request) {
	items, err := s.store.MyOrders(r.Context(), currentUser(r).ID)
	if err != nil {
		marketError(w, err)
		return
	}
	writeJSON(w, 200, items)
}

func (s *Server) order(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "order")
	if !briefUUID.MatchString(id) {
		marketError(w, pgx.ErrNoRows)
		return
	}
	var access postgres.OrderAccess
	if strings.HasPrefix(r.URL.Path, "/api/public/") {
		code := r.Header.Get("X-Order-Code")
		if !briefUUID.MatchString(code) {
			marketError(w, pgx.ErrNoRows)
			return
		}
		access.Digest = security.Digest(s.cfg.KeyHashSecret, "pickup:"+code)
	} else {
		u := currentUser(r)
		access.Owner = u.ID
		access.Admin = u.Role == "admin" && strings.HasPrefix(r.URL.Path, "/api/admin/")
	}
	if r.Method == http.MethodPost {
		var in struct {
			Claim int    `json:"claim"`
			Note  string `json:"note"`
		}
		if decodeJSON(w, r, &in, 2048) != nil {
			writeError(w, 400, "invalid_payment", "请检查付款说明")
			return
		}
		if err := s.store.ReportPayment(r.Context(), id, access, in.Claim, in.Note); err != nil {
			marketError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if index := chi.URLParam(r, "position"); index != "" {
		pos, err := strconv.Atoi(index)
		if err != nil || pos < 0 || pos > 5 {
			marketError(w, pgx.ErrNoRows)
			return
		}
		file, err := s.store.OrderFile(r.Context(), id, access, pos)
		if err != nil {
			marketError(w, err)
			return
		}
		w.Header().Set("Content-Type", file.MIME)
		w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
		_, _ = w.Write(file.Content)
		return
	}
	o, err := s.store.OrderDetail(r.Context(), id, access)
	if err != nil {
		marketError(w, err)
		return
	}
	if version := chi.URLParam(r, "version"); version != "" {
		if version != o.ReceiverID || s.cfg.MarketDailyLimit == 0 {
			marketError(w, pgx.ErrNoRows)
			return
		}
		s.receiverImage(w, r, version)
		return
	}
	if s.cfg.MarketDailyLimit == 0 {
		o.ReceiverID = ""
	}
	writeJSON(w, 200, o)
}

func (s *Server) retryOrder(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "order")
	if !briefUUID.MatchString(id) {
		marketError(w, pgx.ErrNoRows)
		return
	}
	err := s.store.RetryProduction(r.Context(), id, currentUser(r).ID)
	if errors.Is(err, postgres.ErrMarketConflict) {
		writeError(w, 409, "not_failed", "仅失败的订单可以重试")
		return
	}
	if err != nil {
		marketError(w, err)
		return
	}
	w.WriteHeader(204)
}
