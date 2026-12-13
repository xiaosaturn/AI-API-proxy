package httpapi

import (
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"relay/internal/store/postgres"
)

// Image endpoints normally expose an HTTPS URL in `url`. Older upstream
// adapters sometimes put that same URL in the Responses image call's
// `result` field. `attachment://...` is intentionally matched only so it can
// be rejected by the HTTPS validation below; it is a client-local reference,
// not a browser-readable image address.
var imageURLFieldPattern = regexp.MustCompile(`(?i)"(?:url|image_url|imageUrl|result|attachment)"\s*:\s*"((?:\\.|[^"\\])*)"`)

func extractImageURLs(responseBody string) []string {
	seen := make(map[string]struct{})
	urls := make([]string, 0, 4)
	for _, match := range imageURLFieldPattern.FindAllStringSubmatch(responseBody, -1) {
		if len(match) < 2 {
			continue
		}
		value, err := strconv.Unquote(`"` + match[1] + `"`)
		if err != nil {
			continue
		}
		parsed, err := url.Parse(strings.TrimSpace(value))
		if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil {
			continue
		}
		value = parsed.String()
		if _, exists := seen[value]; exists {
			continue
		}
		seen[value] = struct{}{}
		urls = append(urls, value)
		if len(urls) >= 10 {
			break
		}
	}
	return urls
}

func (s *Server) usageImageURLs(w http.ResponseWriter, r *http.Request) {
	id, ok := reviewRequestID(w, r)
	if !ok {
		return
	}
	userID := currentUser(r).ID
	if currentUser(r).Role == "admin" {
		// Admin usage tables can inspect any user's safe image previews, but the
		// endpoint still returns URLs only and never exposes request/response text.
		userID = ""
	}
	endpoint, responseBody, err := s.store.UserRequestResponseBody(r.Context(), userID, id)
	if errors.Is(err, postgres.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "请求不存在")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "server_error", "无法加载图片结果")
		return
	}
	if !strings.HasPrefix(endpoint, "/v1/images/") && endpoint != "/v1/responses" {
		writeJSON(w, http.StatusOK, map[string]any{"items": []string{}})
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"items": extractImageURLs(responseBody)})
}
