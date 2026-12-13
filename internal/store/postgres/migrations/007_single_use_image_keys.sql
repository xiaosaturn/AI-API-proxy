CREATE TABLE IF NOT EXISTS single_use_image_keys (
    api_key_id uuid PRIMARY KEY REFERENCES api_keys(id) ON DELETE CASCADE,
    order_reference text NOT NULL UNIQUE,
    model text NOT NULL DEFAULT 'gpt-image-2' CHECK (model = 'gpt-image-2'),
    image_size text NOT NULL DEFAULT '1024x1024' CHECK (image_size IN ('1024x1024')),
    quality text NOT NULL DEFAULT 'medium' CHECK (quality IN ('medium')),
    image_count integer NOT NULL DEFAULT 1 CHECK (image_count = 1),
    output_format text NOT NULL DEFAULT 'png' CHECK (output_format = 'png'),
    max_cost_microusd bigint NOT NULL DEFAULT 1000000 CHECK (max_cost_microusd > 0),
    state text NOT NULL DEFAULT 'unused' CHECK (state IN ('unused', 'processing', 'consumed', 'reconcile', 'revoked')),
    request_id uuid REFERENCES requests(id),
    consumed_at timestamptz,
    updated_at timestamptz NOT NULL DEFAULT now(),
    created_at timestamptz NOT NULL DEFAULT now(),
    CHECK ((state IN ('processing', 'consumed', 'reconcile')) = (request_id IS NOT NULL)),
    CHECK ((state = 'consumed') = (consumed_at IS NOT NULL))
);

CREATE INDEX IF NOT EXISTS single_use_image_keys_actionable_idx
    ON single_use_image_keys(updated_at DESC)
    WHERE state IN ('unused', 'processing', 'reconcile');
