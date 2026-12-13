package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"relay/internal/marketplace"
)

type Order struct {
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	Delivery    string            `json:"delivery"`
	PriceFen    int               `json:"priceFen"`
	Status      string            `json:"status"`
	Completed   int               `json:"completed"`
	Total       int               `json:"total"`
	CreatedAt   time.Time         `json:"createdAt"`
	Deferred    bool              `json:"deferred,omitempty"`
	DeliveredAt *time.Time        `json:"deliveredAt"`
	Files       []OrderFile       `json:"files,omitempty"`
	LastError   string            `json:"lastError,omitempty"`
	Attempts    int               `json:"attempts,omitempty"`
	Channel     string            `json:"channel,omitempty"`
	Plan        *marketplace.Plan `json:"production,omitempty"`
}

type OrderFile struct {
	Position int    `json:"position"`
	Label    string `json:"label"`
	MIME     string `json:"mime"`
	Size     int    `json:"size"`
	Content  []byte `json:"-"`
}

const orderColumns = `o.id,b.listing->>'name',b.listing->>'delivery',(b.listing->>'priceFen')::int,o.status,o.completed,o.total,o.created_at,o.available_at>now(),o.delivered_at`
const orderFrom = ` FROM marketplace_orders o JOIN marketplace_briefs b USING(id) `

func (o *Order) fields() []any {
	return []any{&o.ID, &o.Name, &o.Delivery, &o.PriceFen, &o.Status, &o.Completed, &o.Total, &o.CreatedAt, &o.Deferred, &o.DeliveredAt}
}

func (s *Store) MyOrders(ctx context.Context, uid string) ([]Order, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+orderColumns+orderFrom+`WHERE o.owner_id=$1 ORDER BY o.created_at DESC`, uid)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Order, error) {
		var o Order
		err := row.Scan(o.fields()...)
		return o, err
	})
}

type OrderAccess struct {
	Admin         bool
	Owner, Digest string
}

const canReadOrder = `o.id=$1 AND ($2 OR o.owner_id=NULLIF($3,'')::uuid OR (o.owner_id IS NULL AND $4<>'' AND o.pickup_digest=$4))`

func (s *Store) OrderDetail(ctx context.Context, id string, access OrderAccess) (Order, error) {
	var o Order
	cols, fields := orderColumns, o.fields()
	if access.Admin {
		cols += `,o.last_error,o.attempts,o.channel_id,o.plan`
		fields = append(fields, &o.LastError, &o.Attempts, &o.Channel, &o.Plan)
	}
	err := s.pool.QueryRow(ctx, `SELECT `+cols+orderFrom+`WHERE `+canReadOrder, id, access.Admin, access.Owner, access.Digest).Scan(fields...)
	if err != nil || o.Status != "delivered" && !access.Admin {
		return o, err
	}
	rows, err := s.pool.Query(ctx, `SELECT position,label,mime,octet_length(content) FROM marketplace_deliverables WHERE order_id=$1 ORDER BY position`, id)
	if err != nil {
		return o, err
	}
	o.Files, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (OrderFile, error) {
		var f OrderFile
		err := row.Scan(&f.Position, &f.Label, &f.MIME, &f.Size)
		return f, err
	})
	return o, err
}

func (s *Store) OrderFile(ctx context.Context, id string, access OrderAccess, pos int) (OrderFile, error) {
	var f OrderFile
	err := s.pool.QueryRow(ctx, `SELECT f.label,f.mime,f.content FROM marketplace_deliverables f JOIN marketplace_orders o ON o.id=f.order_id
 WHERE `+canReadOrder+` AND f.position=$5 AND ($2 OR o.status='delivered')`, id, access.Admin, access.Owner, access.Digest, pos).Scan(&f.Label, &f.MIME, &f.Content)
	return f, err
}

type ProductionJob struct {
	ID, Prompt                    string
	Plan                          marketplace.Plan
	Position, Attempt, PhotoCount int
}

// Each lease covers one deliverable. Never hold a database connection while calling AI.
func (s *Store) ClaimProduction(ctx context.Context, dailyLimit int) (ProductionJob, error) {
	var j ProductionJob
	if dailyLimit <= 0 {
		return j, nil
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return j, err
	}
	defer tx.Rollback(ctx)
	// A worker may have stopped after sending a billable request. Do not silently replay it.
	if _, err = tx.Exec(ctx, `UPDATE marketplace_orders SET status='failed',last_error='制作进程中断，请核对上游后重试',updated_at=now()
 WHERE status='making' AND lease_until<now()`); err != nil {
		return j, err
	}
	err = tx.QueryRow(ctx, `SELECT o.id,o.plan,o.completed,o.attempts+1,b.prompt,
 (SELECT count(*) FROM marketplace_photos WHERE brief_id=o.id)
 FROM marketplace_orders o JOIN marketplace_briefs b USING(id)
 WHERE o.status='queued' AND o.available_at<=now() ORDER BY o.available_at,o.created_at
 LIMIT 1 FOR UPDATE OF o SKIP LOCKED`).Scan(&j.ID, &j.Plan, &j.Position, &j.Attempt, &j.Prompt, &j.PhotoCount)
	if errors.Is(err, pgx.ErrNoRows) {
		return j, tx.Commit(ctx)
	}
	if err != nil {
		return j, err
	}
	tag, err := tx.Exec(ctx, `INSERT INTO marketplace_production_days AS d(day,calls)
 VALUES((now() AT TIME ZONE 'Asia/Shanghai')::date,1) ON CONFLICT(day) DO UPDATE SET calls=d.calls+1 WHERE d.calls<$1`, dailyLimit)
	if err != nil {
		return j, err
	}
	if tag.RowsAffected() == 0 {
		_, err = tx.Exec(ctx, `UPDATE marketplace_orders SET available_at=((now() AT TIME ZONE 'Asia/Shanghai')::date+1)::timestamp AT TIME ZONE 'Asia/Shanghai',last_error='今日制作次数已达上限，次日继续' WHERE id=$1`, j.ID)
		j = ProductionJob{}
	} else {
		_, err = tx.Exec(ctx, `UPDATE marketplace_orders SET status='making',updated_at=now(),attempts=$2,lease_until=now()+interval '6 minutes',last_error='',channel_id='' WHERE id=$1`, j.ID, j.Attempt)
	}
	if err != nil {
		return j, err
	}
	return j, tx.Commit(ctx)
}

// Fence all writes by the attempt number so a stale worker cannot overwrite a retry.
func (s *Store) FinishProduction(ctx context.Context, j ProductionJob, channel string, file OrderFile, failure string) error {
	if failure != "" {
		_, err := s.pool.Exec(ctx, `UPDATE marketplace_orders SET status='failed',last_error=$3,channel_id=$4,lease_until=NULL,updated_at=now()
 WHERE id=$1 AND attempts=$2 AND status='making'`, j.ID, j.Attempt, failure, channel)
		return err
	}
	if len(file.Content) == 0 {
		return errors.New("empty production output")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `UPDATE marketplace_orders SET completed=completed+1,
 status=CASE WHEN completed+1=total THEN 'delivered' ELSE 'queued' END,
 delivered_at=CASE WHEN completed+1=total THEN now() END,
 channel_id=$3,lease_until=NULL,updated_at=now(),available_at=now()
 WHERE id=$1 AND attempts=$2 AND status='making' AND completed=$4`, j.ID, j.Attempt, channel, j.Position)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrMarketConflict
	}
	_, err = tx.Exec(ctx, `INSERT INTO marketplace_deliverables(order_id,position,label,mime,content) VALUES($1,$2,$3,$4,$5)`, j.ID, j.Position, file.Label, file.MIME, file.Content)
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) RetryProduction(ctx context.Context, id, actor string) error {
	tag, err := s.pool.Exec(ctx, `WITH retried AS (
 UPDATE marketplace_orders SET status='queued',last_error='',available_at=now(),updated_at=now()
 WHERE id=$1 AND status='failed' RETURNING id)
 INSERT INTO audit_logs(actor_user_id,action,target_type,target_id,metadata)
 SELECT $2,'brief.retry','brief',id::text,'{}'::jsonb FROM retried`, id, actor)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrMarketConflict
	}
	return err
}
