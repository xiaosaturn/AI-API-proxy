package postgres

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"
	"relay/internal/domain"
)

const MaxReconciliationBatch = 100

type BatchReviewSelection struct {
	RequestIDs []string `json:"request_ids"`
	UserID     string   `json:"user_id,omitempty"`
}

func normalizeReviewUUID(id string) (string, error) {
	var uuid pgtype.UUID
	if err := uuid.Scan(id); err != nil || !uuid.Valid {
		return "", errors.New("用户或请求 ID 格式不正确")
	}
	return uuid.String(), nil
}

func (selection *BatchReviewSelection) Validate() error {
	if len(selection.RequestIDs) > MaxReconciliationBatch || (len(selection.RequestIDs) == 0 && selection.UserID == "") {
		return errors.New("请选择 1 至 100 条请求，或指定一个用户")
	}
	if selection.UserID != "" {
		id, err := normalizeReviewUUID(selection.UserID)
		if err != nil {
			return err
		}
		selection.UserID = id
	}
	seen := make(map[string]bool, len(selection.RequestIDs))
	for i, raw := range selection.RequestIDs {
		id, err := normalizeReviewUUID(raw)
		if err != nil {
			return err
		}
		if seen[id] {
			return errors.New("请求 ID 不能重复")
		}
		seen[id] = true
		selection.RequestIDs[i] = id
	}
	return nil
}

type BatchReviewItem struct {
	Request               domain.RequestRecord `json:"request"`
	SingleUseImageKey     bool                 `json:"single_use_image_key"`
	WalletBalanceMicrousd int64                `json:"wallet_balance_microusd"`
}

type BatchReviewPreview struct {
	Items              []BatchReviewItem `json:"items"`
	TotalCount         int64             `json:"total_count"`
	ExcludedImageCount int64             `json:"excluded_image_count"`
	MissingRequestIDs  []string          `json:"missing_request_ids"`
}

// Preview loads a bounded snapshot without logs or locks. A per-user preview
// excludes image-sale keys: those reservations did not debit the user's wallet.
func (s *Store) PreviewRequestBatch(ctx context.Context, selection BatchReviewSelection) (BatchReviewPreview, error) {
	preview := BatchReviewPreview{Items: []BatchReviewItem{}, MissingRequestIDs: []string{}}
	if err := selection.Validate(); err != nil {
		return preview, err
	}
	const imageKey = `EXISTS(SELECT 1 FROM single_use_image_keys i WHERE i.api_key_id=r.api_key_id)`
	where := `r.id=ANY($2::uuid[]) AND ($1::uuid IS NULL OR r.user_id=$1)`
	if len(selection.RequestIDs) == 0 {
		where = `r.user_id=$1 AND r.status='reconcile' AND NOT ` + imageKey
		if err := s.pool.QueryRow(ctx, `SELECT COUNT(*) FILTER(WHERE NOT `+imageKey+`), COUNT(*) FILTER(WHERE `+imageKey+`)
			FROM requests r WHERE r.user_id=$1 AND r.status='reconcile'`, selection.UserID).Scan(&preview.TotalCount, &preview.ExcludedImageCount); err != nil {
			return preview, err
		}
	}
	args := []any{nullableUUID(selection.UserID)}
	if len(selection.RequestIDs) > 0 {
		args = append(args, selection.RequestIDs)
	}
	rows, err := s.pool.Query(ctx, `SELECT to_jsonb(r) || jsonb_build_object('user_name',u.name,'user_email',u.email,'api_key_name',k.name),
		w.balance_microusd, `+imageKey+`
		FROM requests r JOIN users u ON u.id=r.user_id JOIN api_keys k ON k.id=r.api_key_id
		JOIN wallet_accounts w ON w.user_id=r.user_id WHERE `+where+`
		ORDER BY r.created_at ASC,r.id ASC LIMIT 100`, args...)
	if err != nil {
		return preview, err
	}
	defer rows.Close()
	found := make(map[string]bool)
	for rows.Next() {
		var item BatchReviewItem
		var raw []byte
		if err := rows.Scan(&raw, &item.WalletBalanceMicrousd, &item.SingleUseImageKey); err != nil {
			return preview, err
		}
		if err := json.Unmarshal(raw, &item.Request); err != nil {
			return preview, err
		}
		preview.Items = append(preview.Items, item)
		found[item.Request.ID] = true
	}
	if err := rows.Err(); err != nil {
		return preview, err
	}
	rows.Close()
	balances := map[string]int64{}
	for i := range preview.Items {
		orgID := preview.Items[i].Request.OrganizationID
		if orgID == "" {
			continue
		}
		balance, ok := balances[orgID]
		if !ok {
			org, err := s.Organization(ctx, orgID)
			if err != nil {
				return preview, err
			}
			balance = org.BalanceMicrousd
			balances[orgID] = balance
		}
		preview.Items[i].WalletBalanceMicrousd = balance
	}
	if len(selection.RequestIDs) > 0 {
		preview.TotalCount = int64(len(preview.Items))
		for _, id := range selection.RequestIDs {
			if !found[id] {
				preview.MissingRequestIDs = append(preview.MissingRequestIDs, id)
			}
		}
	}
	return preview, nil
}

type BatchReconciliationItem struct {
	RequestID  string                           `json:"request_id"`
	Settlement *domain.ReconciliationSettlement `json:"settlement,omitempty"`
}

type BatchReconciliationInput struct {
	UserID string                    `json:"user_id,omitempty"`
	Action string                    `json:"action"`
	Note   string                    `json:"note"`
	Items  []BatchReconciliationItem `json:"items"`
}

func (input *BatchReconciliationInput) Validate() error {
	if len(input.Items) < 1 || len(input.Items) > MaxReconciliationBatch {
		return errors.New("每批必须为 1 至 100 条请求")
	}
	selection := BatchReviewSelection{UserID: input.UserID, RequestIDs: make([]string, len(input.Items))}
	for i, item := range input.Items {
		selection.RequestIDs[i] = item.RequestID
	}
	if err := selection.Validate(); err != nil {
		return err
	}
	input.UserID, input.Note = selection.UserID, strings.TrimSpace(input.Note)
	for i := range input.Items {
		input.Items[i].RequestID = selection.RequestIDs[i]
		if err := (domain.ReconciliationInput{Action: input.Action, Note: input.Note, Settlement: input.Items[i].Settlement}).Validate(); err != nil {
			return fmt.Errorf("第 %d 条：%w", i+1, err)
		}
	}
	return nil
}

type BatchReconciliationOutcome struct {
	RequestID string
	Result    ReconciliationResult
	Err       error
}

// Each item is its own atomic transaction. Never hold 100 request/wallet locks
// together, and never select additional requests while executing a batch.
func (s *Store) ResolveRequestBatch(ctx context.Context, actorID string, input BatchReconciliationInput) (string, []BatchReconciliationOutcome, error) {
	if err := input.Validate(); err != nil {
		return "", nil, err
	}
	batchID := rand.Text()
	results := make([]BatchReconciliationOutcome, 0, len(input.Items))
	for _, item := range input.Items {
		result, err := s.resolveRequest(ctx, actorID, item.RequestID, input.UserID, batchID,
			domain.ReconciliationInput{Action: input.Action, Note: input.Note, Settlement: item.Settlement})
		results = append(results, BatchReconciliationOutcome{RequestID: item.RequestID, Result: result, Err: err})
	}
	return batchID, results, nil
}
