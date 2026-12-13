ALTER TABLE requests
    ADD COLUMN IF NOT EXISTS text_cost_microusd bigint NOT NULL DEFAULT 0
        CHECK (text_cost_microusd >= 0),
    ADD COLUMN IF NOT EXISTS image_cost_microusd bigint NOT NULL DEFAULT 0
        CHECK (image_cost_microusd >= 0),
    ADD COLUMN IF NOT EXISTS image_count integer NOT NULL DEFAULT 0
        CHECK (image_count >= 0 AND image_count <= 100),
    ADD COLUMN IF NOT EXISTS billing_source text NOT NULL DEFAULT 'legacy'
        CHECK (billing_source IN (
            'legacy',
            'pending',
            'no_charge',
            'token_usage',
            'token_and_image',
            'image_only',
            'fixed_image',
            'manual'
        ));

UPDATE requests
SET billing_source = 'pending'
WHERE status IN ('reserved', 'reconcile')
  AND billing_source = 'legacy';
