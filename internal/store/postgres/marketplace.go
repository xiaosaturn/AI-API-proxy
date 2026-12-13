package postgres

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"relay/internal/marketplace"
)

var ErrMarketConflict = errors.New("marketplace product has changed")
var ErrBriefLimit = errors.New("brief limit reached")

const productColumns = `listing || jsonb_build_object('id',id,'version',version),template,published,priority,production`

func scanProduct(row pgx.Row) (marketplace.Product, error) {
	var p marketplace.Product
	err := row.Scan(&p.Listing, &p.Template, &p.Published, &p.Priority, &p.Production)
	return p, err
}

func (s *Store) Products(ctx context.Context, admin bool) ([]marketplace.Product, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+productColumns+` FROM marketplace_products WHERE published OR $1 ORDER BY priority,id`, admin)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (marketplace.Product, error) { return scanProduct(row) })
}

func (s *Store) SaveProduct(ctx context.Context, actor string, p marketplace.Product) (int64, error) {
	if p.Production.Images == nil {
		p.Production.Images = []marketplace.Shot{}
	}
	if err := p.Production.Validate(); err != nil {
		return 0, BriefValidationError{err}
	}
	if err := p.Validate(); err != nil {
		return 0, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	for _, example := range p.Examples {
		if strings.HasPrefix(example, "upload-") {
			var existing string
			err = tx.QueryRow(ctx, `SELECT id FROM marketplace_examples WHERE id=$1 FOR SHARE`, example).Scan(&existing)
			if errors.Is(err, pgx.ErrNoRows) {
				return 0, BriefValidationError{errors.New("商品示例图已过期，请重新上传")}
			}
			if err != nil {
				return 0, err
			}
		}
	}
	var version int64
	action := "product.create"
	if p.Version == 0 {
		err = tx.QueryRow(ctx, `INSERT INTO marketplace_products(id,listing,template,published,priority,production)
   VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT DO NOTHING RETURNING version`, p.ID, p.Listing, p.Template, p.Published, p.Priority, p.Production).Scan(&version)
	} else {
		action = "product.update"
		err = tx.QueryRow(ctx, `UPDATE marketplace_products SET listing=$2,template=$3,published=$4,priority=$5,production=$7,version=nextval('marketplace_version')
   WHERE id=$1 AND version=$6 RETURNING version`, p.ID, p.Listing, p.Template, p.Published, p.Priority, p.Version, p.Production).Scan(&version)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrMarketConflict
	}
	if err != nil {
		return 0, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO audit_logs(actor_user_id,action,target_type,target_id,metadata) VALUES($1,$2,'product',$3,$4)`,
		actor, action, p.ID, map[string]any{"version": version, "published": p.Published, "price_fen": p.PriceFen}); err != nil {
		return 0, err
	}
	return version, tx.Commit(ctx)
}

type BriefInput struct {
	Pickup       string            `json:"pickup"`
	PickupDigest string            `json:"-"`
	OwnerID      string            `json:"-"`
	ProductID    string            `json:"productId"`
	Version      int64             `json:"version"`
	SubmissionID string            `json:"submissionId"`
	Contact      string            `json:"contact"`
	Answers      map[string]string `json:"answers"`
}

type BriefPhoto struct {
	MIME string
	Data []byte
}

type BriefSummary struct {
	PriceFen    int       `json:"priceFen"`
	OrderStatus string    `json:"orderStatus"`
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Handled     bool      `json:"handled"`
	CreatedAt   time.Time `json:"createdAt"`
}

type Brief struct {
	ID        string              `json:"id"`
	Listing   marketplace.Listing `json:"listing"`
	Contact   string              `json:"contact"`
	Answers   map[string]string   `json:"answers"`
	Prompt    string              `json:"prompt"`
	Photos    int                 `json:"photos"`
	Handled   bool                `json:"handled"`
	CreatedAt time.Time           `json:"createdAt"`
}

type BriefValidationError struct{ error }

func (s *Store) SubmitBrief(ctx context.Context, input BriefInput, photos []BriefPhoto, source string) (string, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	// Serialize the capacity check across instances, after the upload has completed.
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(60433176)`); err != nil {
		return "", err
	}
	if input.PickupDigest == "" {
		return "", ErrMarketConflict
	}
	var id string
	var same bool
	err = tx.QueryRow(ctx, `SELECT b.id,coalesce(o.pickup_digest=$2,false) FROM marketplace_briefs b LEFT JOIN marketplace_orders o USING(id) WHERE submission_id=$1`, input.SubmissionID, input.PickupDigest).Scan(&id, &same)
	if err == nil && !same {
		return "", ErrMarketConflict
	}
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}
	var receiver Receiver
	if err = tx.QueryRow(ctx, "SELECT version,name FROM marketplace_receiver FOR SHARE").Scan(&receiver.ID, &receiver.Name); errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNoReceiver
	} else if err != nil {
		return "", err
	}
	p, err := scanProduct(tx.QueryRow(ctx, `SELECT `+productColumns+` FROM marketplace_products WHERE id=$1 AND published AND version=$2 FOR SHARE`, input.ProductID, input.Version))
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrMarketConflict
	}
	if err != nil {
		return "", err
	}
	var ready bool
	if err = tx.QueryRow(ctx, `SELECT `+checkoutReady+` FROM (SELECT $1::jsonb AS spec) plan`, p.Production).Scan(&ready); err != nil {
		return "", err
	}
	if !ready {
		return "", ErrNoModel
	}
	prompt, err := p.Render(input.Answers, len(photos))
	if err != nil {
		return "", BriefValidationError{err}
	}
	size := 0
	for _, photo := range photos {
		size += len(photo.Data)
	}
	var limited bool
	err = tx.QueryRow(ctx, `SELECT count(*) FILTER (WHERE source_digest=$1 AND created_at>now()-interval '1 hour')>=10
  OR count(*)>=2000 OR coalesce(sum(photo_bytes),0)+$2>536870912 FROM marketplace_briefs`, source, size).Scan(&limited)
	if err != nil {
		return "", err
	}
	if limited {
		return "", ErrBriefLimit
	}
	err = tx.QueryRow(ctx, `INSERT INTO marketplace_briefs(submission_id,source_digest,contact,listing,answers,prompt,photo_bytes)
 VALUES($1,$2,$3,$4,$5,$6,$7) RETURNING id`, input.SubmissionID, source, input.Contact, p.Listing, input.Answers, prompt, size).Scan(&id)
	if err != nil {
		return "", err
	}
	for i, photo := range photos {
		if _, err = tx.Exec(ctx, `INSERT INTO marketplace_photos(brief_id,position,mime,content) VALUES($1,$2,$3,$4)`, id, i, photo.MIME, photo.Data); err != nil {
			return "", err
		}
	}
	if err = p.Production.Validate(); err != nil {
		return "", BriefValidationError{err}
	}
	_, err = tx.Exec(ctx, `INSERT INTO marketplace_orders(id,owner_id,pickup_digest,plan,total,receiver_id,payee)
 VALUES($1,NULLIF($2,'')::uuid,$3,$4,$5,$6,$7)`, id, input.OwnerID, input.PickupDigest, p.Production, p.Production.Count(), receiver.ID, receiver.Name)
	if err != nil {
		return "", err
	}
	return id, tx.Commit(ctx)
}

func (s *Store) Briefs(ctx context.Context, page int, status, search string) ([]BriefSummary, error) {
	rows, err := s.pool.Query(ctx, `SELECT b.id,listing->>'name',handled,b.created_at,coalesce(o.status,''),(b.listing->>'priceFen')::int
  FROM marketplace_briefs b LEFT JOIN marketplace_orders o USING(id)
  WHERE ($2='' OR o.status=$2) AND ($3='' OR starts_with(replace(b.id::text,'-',''),replace(lower($3),'-','')))
  ORDER BY b.created_at DESC,b.id LIMIT 21 OFFSET $1`, (page-1)*20, status, search)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (BriefSummary, error) {
		var b BriefSummary
		err := row.Scan(&b.ID, &b.Name, &b.Handled, &b.CreatedAt, &b.OrderStatus, &b.PriceFen)
		return b, err
	})
}

func (s *Store) Brief(ctx context.Context, id string) (Brief, error) {
	var b Brief
	err := s.pool.QueryRow(ctx, `SELECT id,listing,contact,answers,prompt,handled,created_at,
 (SELECT count(*) FROM marketplace_photos WHERE brief_id=b.id) FROM marketplace_briefs b WHERE id=$1`, id).Scan(
		&b.ID, &b.Listing, &b.Contact, &b.Answers, &b.Prompt, &b.Handled, &b.CreatedAt, &b.Photos)
	return b, err
}

func (s *Store) BriefImage(ctx context.Context, id string, index int) (BriefPhoto, error) {
	var photo BriefPhoto
	err := s.pool.QueryRow(ctx, `SELECT mime,content FROM marketplace_photos WHERE brief_id=$1 AND position=$2`, id, index).Scan(&photo.MIME, &photo.Data)
	return photo, err
}

func (s *Store) UpdateBrief(ctx context.Context, id string, handled *bool) error {
	query := `DELETE FROM marketplace_briefs WHERE id=$1 AND NOT EXISTS(SELECT 1 FROM marketplace_orders WHERE id=$1 AND (status IN ('queued','making','payment_review') OR (status='failed' AND receipt_id IS NOT NULL)))`
	args := []any{id}
	if handled != nil {
		query = `UPDATE marketplace_briefs SET handled=$2 WHERE id=$1`
		args = append(args, *handled)
	}
	tag, err := s.pool.Exec(ctx, query, args...)
	if err == nil && tag.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}
	return err
}

func (s *Store) DeleteProduct(ctx context.Context, actor, id string, version int64) error {
	tag, err := s.pool.Exec(ctx, `WITH removed AS (
 DELETE FROM marketplace_products WHERE id=$1 AND version=$2 AND NOT published RETURNING id)
 INSERT INTO audit_logs(actor_user_id,action,target_type,target_id,metadata)
 SELECT $3,'product.delete','product',id,'{}'::jsonb FROM removed`, id, version, actor)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrMarketConflict
	}
	return err
}

func (s *Store) AddExample(ctx context.Context, photo BriefPhoto) (string, error) {
	var id string
	err := s.pool.QueryRow(ctx, `INSERT INTO marketplace_examples(mime,content) VALUES($1,$2) RETURNING id`, photo.MIME, photo.Data).Scan(&id)
	return id, err
}

func (s *Store) ProductImage(ctx context.Context, id string, admin bool) (BriefPhoto, error) {
	var photo BriefPhoto
	err := s.pool.QueryRow(ctx, `SELECT mime,content FROM marketplace_examples WHERE id=$1 AND
 ($2 OR EXISTS(SELECT 1 FROM marketplace_products WHERE published AND listing->'examples' ? $1))`, id, admin).Scan(&photo.MIME, &photo.Data)
	return photo, err
}

func (s *Store) PurgeBriefs(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM marketplace_briefs b WHERE created_at < now()-interval '30 days'
 AND NOT EXISTS(SELECT 1 FROM marketplace_orders o WHERE o.id=b.id AND o.payment_required
 AND (o.status IN ('payment_review','queued','making','failed') OR o.delivered_at>now()-interval '30 days'
 OR (o.status='payment_issue' AND o.updated_at>now()-interval '30 days')))`)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `DELETE FROM marketplace_examples e WHERE created_at<now()-interval '1 day'
 AND NOT EXISTS(SELECT 1 FROM marketplace_products p WHERE p.listing->'examples' ? e.id)`)
	return err
}
