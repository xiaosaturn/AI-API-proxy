package postgres

import (
	"encoding/base64"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

type CursorPage struct {
	PageSize   int    `json:"page_size"`
	HasMore    bool   `json:"has_more"`
	NextCursor string `json:"next_cursor,omitempty"`
	TotalCount int64  `json:"total_count,omitempty"`
	TotalPages int    `json:"total_pages,omitempty"`
}

type HistoryFilter struct {
	UserID string
	From   *time.Time
	To     *time.Time
	Cursor string
	Limit  int
}

type RequestHistoryFilter struct {
	HistoryFilter
	Status   string
	Model    string
	Endpoint string
}

type AuditHistoryFilter struct {
	HistoryFilter
	Action     string
	TargetType string
}

type historyCursor struct {
	CreatedAt time.Time `json:"created_at"`
	ID        string    `json:"id"`
}

func normalizePageSize(limit int) int {
	if limit < 1 || limit > 100 {
		return 20
	}
	return limit
}

func totalPages(totalCount int64, pageSize int) int {
	if totalCount <= 0 {
		return 1
	}
	return int((totalCount + int64(pageSize) - 1) / int64(pageSize))
}

func encodeHistoryCursor(createdAt time.Time, id string) string {
	payload, _ := json.Marshal(historyCursor{CreatedAt: createdAt.UTC(), ID: id})
	return base64.RawURLEncoding.EncodeToString(payload)
}

func decodeHistoryCursor(value string) (historyCursor, error) {
	if value == "" {
		return historyCursor{}, nil
	}
	payload, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil {
		return historyCursor{}, ErrInvalidCursor
	}
	var cursor historyCursor
	if err := json.Unmarshal(payload, &cursor); err != nil || cursor.CreatedAt.IsZero() || !validUUID(cursor.ID) {
		return historyCursor{}, ErrInvalidCursor
	}
	return cursor, nil
}

func validateHistoryFilter(filter HistoryFilter) error {
	if filter.UserID != "" && !validUUID(filter.UserID) {
		return ErrInvalidFilter
	}
	if filter.From != nil && filter.To != nil && filter.From.After(*filter.To) {
		return ErrInvalidFilter
	}
	return nil
}

func validUUID(value string) bool {
	var uuid pgtype.UUID
	return uuid.Scan(value) == nil && uuid.Valid
}
