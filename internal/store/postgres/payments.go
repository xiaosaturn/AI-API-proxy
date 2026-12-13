package postgres

import (
	"context"
	"crypto/sha256"
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

var (
	ErrNoModel      = errors.New("该商品暂无可用制作渠道，请联系商家后再下单")
	ErrNoReceiver   = errors.New("收款码暂未配置，请联系商家后再下单")
	ErrPaymentState = errors.New("付款状态已更新，请刷新订单后核对")
	ErrReceiptUsed  = errors.New("该微信交易单号已核销，请核对收款记录，勿重复确认")
)

// Match the same enabled/allowlist rules as OpenAIChannelsForModel. Checking
// configuration never invokes an upstream or consumes a production attempt.
const checkoutReady = `NOT EXISTS (
 SELECT 1 FROM unnest(ARRAY[
    spec->>'textModel',
    CASE WHEN jsonb_array_length(spec->'images')>0 THEN spec->>'imageModel' END
 ]) AS m(model)
 WHERE m.model<>'' AND NOT EXISTS (
    SELECT 1 FROM openai_channels WHERE enabled AND
    (cardinality(model_allowlist)=0 OR m.model=ANY(model_allowlist))
 )
)`

func (s *Store) CheckoutAvailable(ctx context.Context, product string) (bool, error) {
	var ready bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM marketplace_receiver,
        (SELECT production AS spec FROM marketplace_products WHERE id=$1 AND published) product WHERE `+checkoutReady+`)`, product).Scan(&ready)
	return ready, err
}

type Receiver struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func (s *Store) Receiver(ctx context.Context) (Receiver, error) {
	var v Receiver
	err := s.pool.QueryRow(ctx, "SELECT version,name FROM marketplace_receiver").Scan(&v.ID, &v.Name)
	if errors.Is(err, pgx.ErrNoRows) {
		return Receiver{}, nil
	}
	return v, err
}

// Replacing a code invalidates the old image immediately. Existing orders retain
// the original payee and can still submit a claim if already paid.
func (s *Store) SetReceiver(ctx context.Context, actor, name string, img BriefPhoto) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var id string
	if name == "" {
		err = tx.QueryRow(ctx, "DELETE FROM marketplace_receiver RETURNING version").Scan(&id)
	} else {
		err = tx.QueryRow(ctx, `INSERT INTO marketplace_receiver(name,mime,image) VALUES($1,$2,$3)
        ON CONFLICT(singleton) DO UPDATE SET version=gen_random_uuid(),name=$1,mime=$2,image=$3 RETURNING version`, name, img.MIME, img.Data).Scan(&id)
	}
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO audit_logs(actor_user_id,action,target_type,target_id,metadata)
        VALUES($1,'market.receiver','receiver',$2,jsonb_build_object('enabled',$3::boolean))`, actor, id, name != "")
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *Store) ReceiverImage(ctx context.Context, version string) (BriefPhoto, error) {
	var img BriefPhoto
	err := s.pool.QueryRow(ctx, "SELECT mime,image FROM marketplace_receiver WHERE version=$1", version).Scan(&img.MIME, &img.Data)
	return img, err
}

func (s *Store) ReportPayment(ctx context.Context, id string, access OrderAccess, claim int, note string) error {
	note = strings.TrimSpace(note)
	if note == "" || utf8.RuneCountInString(note) > 100 {
		return BriefValidationError{errors.New("请填写 1–100 字的付款说明")}
	}
	tag, err := s.pool.Exec(ctx, `UPDATE marketplace_orders o SET status='payment_review',claim_no=claim_no+1,claim_note=$5,
        claimed_at=now(),updated_at=now(),review_note='' WHERE `+canReadOrder+` AND claim_no=$6
        AND status IN ('awaiting_payment','payment_issue') AND payment_required AND receipt_id IS NULL`,
		id, false, access.Owner, access.Digest, note, claim)
	if err == nil && tag.RowsAffected() != 1 {
		return ErrPaymentState
	}
	return err
}

type PaymentReview struct {
	Claim       int    `json:"claim"`
	Decision    string `json:"decision"`
	AmountFen   int    `json:"amountFen"`
	Transaction string `json:"transaction"`
	Reason      string `json:"reason"`
}

var referenceFormat = regexp.MustCompile("^[0-9A-Z]{10,64}$")

func (s *Store) ReviewPayment(ctx context.Context, id, actor string, in PaymentReview) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var price int
	err = tx.QueryRow(ctx, `SELECT (b.listing->>'priceFen')::int`+orderFrom+`WHERE o.id=$1 AND o.status='payment_review'
        AND o.claim_no=$2 AND o.payment_required AND o.receipt_id IS NULL FOR UPDATE OF o`, id, in.Claim).Scan(&price)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrPaymentState
	}
	if err != nil {
		return err
	}
	switch in.Decision {
	case "confirm":
		if price < 1 || price != in.AmountFen {
			return BriefValidationError{errors.New("实收金额与下单金额不一致，不可放行")}
		}
		ref := strings.ToUpper(strings.TrimSpace(in.Transaction))
		if !referenceFormat.MatchString(ref) {
			return BriefValidationError{errors.New("请填写微信账单中的完整交易单号（10–64 位数字或字母）")}
		}
		digest := sha256.Sum256([]byte("wechat:" + ref))
		tag, err := tx.Exec(ctx, `INSERT INTO marketplace_receipts(order_id,transaction_digest,transaction_tail,amount_fen,actor_id)
            VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING`, id, digest[:], ref[len(ref)-4:], price, actor)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return ErrReceiptUsed
		}
		_, err = tx.Exec(ctx, `UPDATE marketplace_orders SET status='queued',receipt_id=id,available_at=now(),updated_at=now() WHERE id=$1`, id)
		if err != nil {
			return err
		}
	case "return":
		note := strings.TrimSpace(in.Reason)
		if note == "" || utf8.RuneCountInString(note) > 160 {
			return BriefValidationError{errors.New("请填写 1–160 字的退回原因")}
		}
		_, err = tx.Exec(ctx, `UPDATE marketplace_orders SET status='payment_issue',review_note=$2,updated_at=now() WHERE id=$1`, id, note)
		if err != nil {
			return err
		}
	default:
		return BriefValidationError{errors.New("请选择核实结果")}
	}
	_, err = tx.Exec(ctx, `INSERT INTO audit_logs(actor_user_id,action,target_type,target_id,metadata)
        VALUES($1,$2,'brief',$3,jsonb_build_object('claim',$4::integer,'price_fen',$5::integer))`,
		actor, "market.payment."+in.Decision, id, in.Claim, price)
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}
