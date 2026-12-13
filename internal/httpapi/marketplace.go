package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	_ "golang.org/x/image/webp"

	"relay/internal/marketplace"
	"relay/internal/security"
	"relay/internal/store/postgres"
)

func marketError(w http.ResponseWriter, err error) {
	var invalid postgres.BriefValidationError
	switch {
	case errors.Is(err, postgres.ErrNoReceiver), errors.Is(err, postgres.ErrNoModel):
		writeError(w, 503, "checkout_unavailable", err.Error())
	case errors.Is(err, postgres.ErrPaymentState), errors.Is(err, postgres.ErrReceiptUsed):
		writeError(w, 409, "payment_conflict", err.Error())
	case errors.Is(err, postgres.ErrMarketConflict):
		writeError(w, 409, "product_changed", "商品已更新、已下架或标识已存在，请刷新后核对")
	case errors.Is(err, postgres.ErrBriefLimit):
		writeError(w, 429, "brief_limit", "暂时无法接收更多需求，请稍后重试或联系商家")
	case errors.Is(err, pgx.ErrNoRows):
		writeError(w, 404, "not_found", "需求或素材不存在")
	case errors.As(err, &invalid):
		writeError(w, 400, "invalid_brief", err.Error())
	default:
		writeError(w, 500, "server_error", "商城操作失败，请稍后重试")
	}
}

func (s *Server) publicProducts(w http.ResponseWriter, r *http.Request) {
	items, err := s.store.Products(r.Context(), false)
	if err != nil {
		marketError(w, err)
		return
	}
	listings := make([]marketplace.Listing, 0, len(items))
	for _, p := range items {
		listings = append(listings, p.Listing)
	}
	writeJSON(w, 200, listings)
}

func (s *Server) adminProducts(w http.ResponseWriter, r *http.Request) {
	items, err := s.store.Products(r.Context(), true)
	if err != nil {
		marketError(w, err)
		return
	}
	writeJSON(w, 200, items)
}

func (s *Server) saveProduct(w http.ResponseWriter, r *http.Request) {
	var p marketplace.Product
	if err := decodeJSON(w, r, &p, 256<<10); err != nil {
		writeError(w, 400, "invalid_product", err.Error())
		return
	}
	if err := p.Validate(); err != nil {
		writeError(w, 400, "invalid_product", err.Error())
		return
	}
	if r.Method == http.MethodPost && p.Version != 0 || r.Method == http.MethodPut && (p.Version < 1 || chi.URLParam(r, "product") != p.ID) {
		writeError(w, 400, "invalid_product", "商品标识或版本不符")
		return
	}
	version, err := s.store.SaveProduct(r.Context(), currentUser(r).ID, p)
	if err != nil {
		marketError(w, err)
		return
	}
	p.Version = version
	writeJSON(w, 200, p)
}

func (s *Server) previewProduct(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Product marketplace.Product `json:"product"`
		Answers map[string]string   `json:"answers"`
		Photos  int                 `json:"photos"`
	}
	if err := decodeJSON(w, r, &input, 384<<10); err != nil {
		writeError(w, 400, "invalid_product", err.Error())
		return
	}
	if err := input.Product.Production.Validate(); err != nil {
		writeError(w, 400, "invalid_product", err.Error())
		return
	}
	prompt, err := input.Product.Render(input.Answers, input.Photos)
	if err != nil {
		writeError(w, 400, "invalid_product", err.Error())
		return
	}
	writeJSON(w, 200, map[string]string{"prompt": prompt})
}

func (s *Server) deleteProduct(w http.ResponseWriter, r *http.Request) {
	version, err := strconv.ParseInt(r.URL.Query().Get("version"), 10, 64)
	if err != nil || version < 1 {
		writeError(w, 400, "invalid_product", "请提供商品版本")
		return
	}
	if err = s.store.DeleteProduct(r.Context(), currentUser(r).ID, chi.URLParam(r, "product"), version); err != nil {
		marketError(w, err)
		return
	}
	w.WriteHeader(204)
}

func readMarketPhoto(reader io.Reader) (postgres.BriefPhoto, error) {
	data, err := io.ReadAll(io.LimitReader(reader, (2<<20)+1))
	if err != nil || len(data) > 2<<20 {
		return postgres.BriefPhoto{}, errors.New("图片每张不超过 2 MiB")
	}
	cfg, kind, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || (kind != "jpeg" && kind != "png" && kind != "webp") || cfg.Width < 1 || cfg.Height < 1 || int64(cfg.Width)*int64(cfg.Height) > 25000000 {
		return postgres.BriefPhoto{}, errors.New("请上传有效的 JPG、PNG 或 WebP 图片，最多 2500 万像素")
	}
	return postgres.BriefPhoto{MIME: "image/" + kind, Data: data}, nil
}

func (s *Server) uploadExample(w http.ResponseWriter, r *http.Request) {
	photo, err := readMarketPhoto(r.Body)
	if err != nil {
		writeError(w, 400, "invalid_image", err.Error())
		return
	}
	id, err := s.store.AddExample(r.Context(), photo)
	if err != nil {
		marketError(w, err)
		return
	}
	writeJSON(w, 201, map[string]string{"id": id})
}

func (s *Server) productImage(admin bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		photo, err := s.store.ProductImage(r.Context(), chi.URLParam(r, "example"), admin)
		if err != nil {
			marketError(w, err)
			return
		}
		w.Header().Set("Content-Type", photo.MIME)
		_, _ = w.Write(photo.Data)
	}
}

var briefUUID = regexp.MustCompile(`^[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}$`)
var briefUploads = make(chan struct{}, 4)

func readBrief(r *http.Request) (postgres.BriefInput, []postgres.BriefPhoto, error) {
	var b postgres.BriefInput
	var photos []postgres.BriefPhoto
	invalid := errors.New("请检查需求表单和联系方式")
	reader, err := r.MultipartReader()
	if err != nil {
		return b, nil, invalid
	}
	for {
		part, err := reader.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return b, nil, invalid
		}
		switch part.FormName() {
		case "payload":
			if b.SubmissionID != "" {
				return b, nil, invalid
			}
			raw, err := io.ReadAll(io.LimitReader(part, 192<<10+1))
			if err != nil || len(raw) > 192<<10 || json.Unmarshal(raw, &b) != nil || !briefUUID.MatchString(b.SubmissionID) {
				return b, nil, invalid
			}
		case "images":
			if len(photos) >= 5 {
				return b, nil, errors.New("最多上传 5 张图片")
			}
			photo, err := readMarketPhoto(part)
			if err != nil {
				return b, nil, err
			}
			photos = append(photos, photo)
		default:
			return b, nil, invalid
		}
	}
	b.Contact = strings.TrimSpace(b.Contact)
	if !briefUUID.MatchString(b.SubmissionID) || len([]rune(b.Contact)) < 4 || len([]rune(b.Contact)) > 120 || strings.ContainsAny(b.Contact, "\x00\r\n") || b.Answers == nil {
		return b, nil, invalid
	}
	return b, photos, nil
}

func (s *Server) submitBrief(w http.ResponseWriter, r *http.Request) {
	if s.cfg.MarketDailyLimit == 0 {
		writeError(w, 503, "marketplace_paused", "自动制作已暂停，请稍后再试或联系商家")
		return
	}
	source := security.Digest(s.cfg.KeyHashSecret, "marketplace:"+s.clientIP(r))
	if s.limiter != nil {
		ok, _, err := s.limiter.AllowRPM(r.Context(), "marketplace:"+source, 10)
		if err != nil || !ok {
			marketError(w, postgres.ErrBriefLimit)
			return
		}
	}
	select {
	case briefUploads <- struct{}{}:
		defer func() { <-briefUploads }()
	default:
		marketError(w, postgres.ErrBriefLimit)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 11<<20)
	b, photos, err := readBrief(r)
	if err != nil {
		writeError(w, 400, "invalid_brief", err.Error())
		return
	}
	if !briefUUID.MatchString(b.Pickup) || b.Pickup == b.SubmissionID {
		writeError(w, 409, "refresh_required", "请刷新页面后提交，以获取专属取件链接")
		return
	}
	b.PickupDigest = security.Digest(s.cfg.KeyHashSecret, "pickup:"+b.Pickup)
	if r.URL.Path == "/api/briefs" {
		u := currentUser(r)
		if u.Status != "active" {
			writeError(w, 403, "disabled", "该账号已停用")
			return
		}
		b.OwnerID = u.ID
	}
	id, err := s.store.SubmitBrief(r.Context(), b, photos, source)
	if err != nil {
		marketError(w, err)
		return
	}
	writeJSON(w, 201, map[string]string{"id": id})
}

func (s *Server) listBriefs(w http.ResponseWriter, r *http.Request) {
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if page < 1 || page > 10000 {
		page = 1
	}
	items, err := s.store.Briefs(r.Context(), page, r.URL.Query().Get("status"), strings.TrimSpace(r.URL.Query().Get("order")))
	if err != nil {
		marketError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"items": items[:min(len(items), 20)], "more": len(items) > 20, "dailyLimit": s.cfg.MarketDailyLimit})
}

func (s *Server) briefDetail(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "brief")
	if !briefUUID.MatchString(id) {
		marketError(w, pgx.ErrNoRows)
		return
	}
	b, err := s.store.Brief(r.Context(), id)
	if err != nil {
		marketError(w, err)
		return
	}
	writeJSON(w, 200, b)
}

func (s *Server) briefPhoto(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "brief")
	idx, err := strconv.Atoi(chi.URLParam(r, "position"))
	if err != nil || idx < 0 || idx > 4 || !briefUUID.MatchString(id) {
		marketError(w, pgx.ErrNoRows)
		return
	}
	photo, err := s.store.BriefImage(r.Context(), id, idx)
	if err != nil {
		marketError(w, err)
		return
	}
	w.Header().Set("Content-Type", photo.MIME)
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	_, _ = w.Write(photo.Data)
}

func (s *Server) updateBrief(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "brief")
	if !briefUUID.MatchString(id) {
		marketError(w, pgx.ErrNoRows)
		return
	}
	var input struct {
		Handled *bool `json:"handled"`
	}
	action := "brief.delete"
	if r.Method != http.MethodDelete {
		if decodeJSON(w, r, &input, 1024) != nil || input.Handled == nil {
			writeError(w, 400, "invalid_brief", "请选择处理状态")
			return
		}
		action = "brief.update"
	}
	if err := s.store.UpdateBrief(r.Context(), id, input.Handled); err != nil {
		marketError(w, err)
		return
	}
	_ = s.store.Audit(r.Context(), currentUser(r).ID, action, "brief", id, map[string]any{"handled": input.Handled})
	w.WriteHeader(204)
}
