-- A personal WeChat collection code has no payment callback. Only a reviewed
-- receipt can release a new order. Existing orders keep their original terms.
CREATE TABLE marketplace_receiver (
    singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),
    version uuid NOT NULL DEFAULT gen_random_uuid(),
    name text NOT NULL,
    mime text NOT NULL,
    image bytea NOT NULL
);

-- Retain a minimal reconciliation record even when the associated files expire.
CREATE TABLE marketplace_receipts (
    order_id uuid PRIMARY KEY,
    transaction_digest bytea NOT NULL UNIQUE,
    transaction_tail text NOT NULL,
    amount_fen integer NOT NULL CHECK(amount_fen > 0),
    actor_id uuid NOT NULL,
    confirmed_at timestamptz NOT NULL DEFAULT now()
);

ALTER TABLE marketplace_orders
    DROP CONSTRAINT marketplace_orders_status_check,
    ADD COLUMN payment_required boolean NOT NULL DEFAULT false,
    ADD COLUMN receiver_id uuid,
    ADD COLUMN payee text NOT NULL DEFAULT '',
    ADD COLUMN claim_no integer NOT NULL DEFAULT 0,
    ADD COLUMN claim_note text NOT NULL DEFAULT '',
    ADD COLUMN claimed_at timestamptz,
    ADD COLUMN review_note text NOT NULL DEFAULT '',
    ADD COLUMN receipt_id uuid REFERENCES marketplace_receipts(order_id),
    ALTER COLUMN status SET DEFAULT 'awaiting_payment',
    ADD CONSTRAINT order_state CHECK (status IN ('awaiting_payment','payment_review','payment_issue','queued','making','failed','delivered')),
    ADD CONSTRAINT order_paid_before_production CHECK (
        (NOT payment_required AND receipt_id IS NULL AND status IN ('queued','making','failed','delivered'))
        OR (payment_required AND receiver_id IS NOT NULL AND payee <> '' AND (
            (status IN ('awaiting_payment','payment_review','payment_issue') AND receipt_id IS NULL)
            OR (status IN ('queued','making','failed','delivered') AND receipt_id IS NOT NULL AND receipt_id=id)
        ))
    );
ALTER TABLE marketplace_orders ALTER COLUMN payment_required SET DEFAULT true;
