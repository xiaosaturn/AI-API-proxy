CREATE TABLE IF NOT EXISTS user_price_overrides (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    model text NOT NULL,
    price_type text NOT NULL CHECK (price_type IN ('text', 'image')),
    image_size text NOT NULL DEFAULT '',
    image_quality text NOT NULL DEFAULT '',
    multiplier_ppm bigint NOT NULL CHECK (multiplier_ppm BETWEEN 1 AND 100000000),
    active boolean NOT NULL DEFAULT true,
    created_by uuid REFERENCES users(id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT user_price_overrides_shape_check CHECK (
        (price_type='text' AND image_size='' AND image_quality='')
        OR
        (price_type='image'
            AND image_size IN ('1024x1024','1536x1024','1024x1536','2048x2048','2048x1152','3840x2160','2160x3840')
            AND image_quality IN ('low','medium','high'))
    )
);

CREATE UNIQUE INDEX IF NOT EXISTS model_prices_one_active_sku_idx
    ON model_prices(model, price_type, image_size, image_quality)
    WHERE active=true;

CREATE UNIQUE INDEX IF NOT EXISTS user_price_overrides_one_active_sku_idx
    ON user_price_overrides(user_id, model, price_type, image_size, image_quality)
    WHERE active=true;

CREATE INDEX IF NOT EXISTS user_price_overrides_created_by_idx
    ON user_price_overrides(created_by)
    WHERE created_by IS NOT NULL;
