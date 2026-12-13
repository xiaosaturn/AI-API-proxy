package httpapi

import (
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"

	"relay/internal/store/postgres"
)

func (s *Server) checkout(w http.ResponseWriter, r *http.Request) {
	ready, err := s.store.CheckoutAvailable(r.Context(), r.URL.Query().Get("product"))
	if err != nil {
		marketError(w, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"available": ready && s.cfg.MarketDailyLimit > 0})
}

func (s *Server) receiverImage(w http.ResponseWriter, r *http.Request, version string) {
	if !briefUUID.MatchString(version) {
		marketError(w, pgx.ErrNoRows)
		return
	}
	img, err := s.store.ReceiverImage(r.Context(), version)
	if err != nil {
		marketError(w, err)
		return
	}
	w.Header().Set("Content-Type", img.MIME)
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	_, _ = w.Write(img.Data)
}

func (s *Server) receiver(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		if version := chi.URLParam(r, "version"); version != "" {
			s.receiverImage(w, r, version)
			return
		}
		v, err := s.store.Receiver(r.Context())
		if err != nil {
			marketError(w, err)
			return
		}
		writeJSON(w, 200, v)
		return
	}
	var name string
	var img postgres.BriefPhoto
	if r.Method == http.MethodPut {
		r.Body = http.MaxBytesReader(w, r.Body, (2<<20)+8192)
		if r.ParseMultipartForm(2<<20) != nil {
			writeError(w, 400, "invalid_qr", "收款码文件不能超过 2 MiB")
			return
		}
		defer r.MultipartForm.RemoveAll()
		name = strings.TrimSpace(r.PostForm.Get("name"))
		if name == "" || utf8.RuneCountInString(name) > 50 {
			writeError(w, 400, "invalid_name", "请填写微信显示的收款人名称")
			return
		}
		file, _, err := r.FormFile("qr")
		if err != nil {
			writeError(w, 400, "invalid_qr", "请上传微信收款码")
			return
		}
		defer file.Close()
		img, err = readMarketPhoto(file)
		if err != nil {
			writeError(w, 400, "invalid_qr", err.Error())
			return
		}
	}
	if err := s.store.SetReceiver(r.Context(), currentUser(r).ID, name, img); err != nil {
		marketError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) reviewPayment(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "order")
	if !briefUUID.MatchString(id) {
		marketError(w, pgx.ErrNoRows)
		return
	}
	var in postgres.PaymentReview
	if decodeJSON(w, r, &in, 4096) != nil {
		writeError(w, 400, "invalid_review", "核对信息格式不正确")
		return
	}
	if err := s.store.ReviewPayment(r.Context(), id, currentUser(r).ID, in); err != nil {
		marketError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
