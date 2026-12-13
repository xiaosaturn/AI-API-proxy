package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"relay/internal/domain"
)

func nullableUUID(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func (s *Store) CreateAPICallLog(ctx context.Context, item domain.APICallLog) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO api_call_logs(user_id,api_key_id,request_id,method,endpoint,model,status,http_status,error_code,latency_ms,
			request_body,response_body,request_truncated,response_truncated,diagnostics)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)`,
		nullableUUID(item.UserID), nullableUUID(item.APIKeyID), nullableUUID(item.RequestID),
		item.Method, item.Endpoint, item.Model, item.Status, item.HTTPStatus, item.ErrorCode, item.LatencyMS,
		item.RequestBody, item.ResponseBody, item.RequestTruncated, item.ResponseTruncated, item.Diagnostics)
	return err
}

func (s *Store) APICallLogByID(ctx context.Context, logID string) (domain.APICallLog, error) {
	var item domain.APICallLog
	err := s.pool.QueryRow(ctx, `
		SELECT l.id,COALESCE(l.user_id::text,''),COALESCE(u.email,''),COALESCE(u.name,''),
		       COALESCE(l.api_key_id::text,''),COALESCE(k.name,''),COALESCE(l.request_id::text,''),
		       l.method,l.endpoint,l.model,l.status,l.http_status,l.error_code,l.latency_ms,
		       l.request_body,l.response_body,l.request_truncated,l.response_truncated,l.created_at,l.diagnostics
		FROM api_call_logs l
		LEFT JOIN users u ON u.id=l.user_id
		LEFT JOIN api_keys k ON k.id=l.api_key_id
		WHERE l.id=$1`, logID).Scan(
		&item.ID, &item.UserID, &item.UserEmail, &item.UserName,
		&item.APIKeyID, &item.APIKeyName, &item.RequestID, &item.Method, &item.Endpoint,
		&item.Model, &item.Status, &item.HTTPStatus, &item.ErrorCode, &item.LatencyMS,
		&item.RequestBody, &item.ResponseBody, &item.RequestTruncated, &item.ResponseTruncated,
		&item.CreatedAt, &item.Diagnostics)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.APICallLog{}, ErrNotFound
	}
	if err != nil {
		return domain.APICallLog{}, err
	}
	return item, nil
}

func (s *Store) ListAPICallLogs(ctx context.Context, status string, limit int) ([]domain.APICallLog, error) {
	if limit < 1 || limit > 500 {
		limit = 200
	}
	rows, err := s.pool.Query(ctx, `
		SELECT l.id,COALESCE(l.user_id::text,''),COALESCE(u.email,''),COALESCE(u.name,''),
		       COALESCE(l.api_key_id::text,''),COALESCE(k.name,''),COALESCE(l.request_id::text,''),
		       l.method,l.endpoint,l.model,l.status,l.http_status,l.error_code,l.latency_ms,l.created_at
		FROM api_call_logs l
		LEFT JOIN users u ON u.id=l.user_id
		LEFT JOIN api_keys k ON k.id=l.api_key_id
		WHERE ($1='' OR l.status=$1)
		ORDER BY l.created_at DESC
		LIMIT $2`, status, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]domain.APICallLog, 0)
	for rows.Next() {
		var item domain.APICallLog
		if err := rows.Scan(&item.ID, &item.UserID, &item.UserEmail, &item.UserName,
			&item.APIKeyID, &item.APIKeyName, &item.RequestID, &item.Method, &item.Endpoint,
			&item.Model, &item.Status, &item.HTTPStatus, &item.ErrorCode, &item.LatencyMS,
			&item.CreatedAt); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Store) ListAPICallLogsPage(ctx context.Context, status, cursorValue string, limit int) ([]domain.APICallLog, CursorPage, error) {
	cursor, err := decodeHistoryCursor(cursorValue)
	if err != nil {
		return nil, CursorPage{}, err
	}
	pageSize := normalizePageSize(limit)
	var totalCount int64
	if err := s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM api_call_logs WHERE ($1='' OR status=$1)`, status).Scan(&totalCount); err != nil {
		return nil, CursorPage{}, err
	}
	args := []any{status}
	cursorCondition := ""
	if !cursor.CreatedAt.IsZero() {
		args = append(args, cursor.CreatedAt, cursor.ID)
		cursorCondition = fmt.Sprintf(" AND (l.created_at,l.id) < ($%d,$%d)", len(args)-1, len(args))
	}
	args = append(args, pageSize+1)
	rows, err := s.pool.Query(ctx, `
		SELECT l.id,COALESCE(l.user_id::text,''),COALESCE(u.email,''),COALESCE(u.name,''),
		       COALESCE(l.api_key_id::text,''),COALESCE(k.name,''),COALESCE(l.request_id::text,''),
		       l.method,l.endpoint,l.model,l.status,l.http_status,l.error_code,l.latency_ms,l.created_at
		FROM api_call_logs l
		LEFT JOIN users u ON u.id=l.user_id
		LEFT JOIN api_keys k ON k.id=l.api_key_id
		WHERE ($1='' OR l.status=$1)`+cursorCondition+`
		ORDER BY l.created_at DESC,l.id DESC
		LIMIT $`+fmt.Sprint(len(args)), args...)
	if err != nil {
		return nil, CursorPage{}, err
	}
	defer rows.Close()
	items := make([]domain.APICallLog, 0, pageSize+1)
	for rows.Next() {
		var item domain.APICallLog
		if err := rows.Scan(&item.ID, &item.UserID, &item.UserEmail, &item.UserName,
			&item.APIKeyID, &item.APIKeyName, &item.RequestID, &item.Method, &item.Endpoint,
			&item.Model, &item.Status, &item.HTTPStatus, &item.ErrorCode, &item.LatencyMS,
			&item.CreatedAt); err != nil {
			return nil, CursorPage{}, err
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, CursorPage{}, err
	}
	page := CursorPage{
		PageSize: pageSize, HasMore: len(items) > pageSize,
		TotalCount: totalCount, TotalPages: totalPages(totalCount, pageSize),
	}
	if page.HasMore {
		items = items[:pageSize]
		last := items[len(items)-1]
		page.NextCursor = encodeHistoryCursor(last.CreatedAt, last.ID)
	}
	return items, page, nil
}
