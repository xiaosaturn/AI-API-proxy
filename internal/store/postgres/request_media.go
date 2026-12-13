package postgres

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5"
)

// UserRequestResponseBody returns the latest sanitized response body for one
// of the current user's requests. The HTTP layer extracts only public image
// URLs from it; prompts, tokens and other response fields never leave here.
func (s *Store) UserRequestResponseBody(ctx context.Context, userID, requestID string) (string, string, error) {
	var endpoint, responseBody string
	err := s.pool.QueryRow(ctx, `
		SELECT r.endpoint,COALESCE(log.response_body,'')
		FROM requests r
		LEFT JOIN LATERAL (
			SELECT response_body
			FROM api_call_logs
			WHERE request_id=r.id
			ORDER BY created_at DESC,id DESC
			LIMIT 1
		) log ON true
		WHERE r.id=$1 AND ($2='' OR r.user_id=$2)`, requestID, userID).Scan(&endpoint, &responseBody)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", ErrNotFound
	}
	if err != nil {
		return "", "", err
	}
	return endpoint, responseBody, nil
}
