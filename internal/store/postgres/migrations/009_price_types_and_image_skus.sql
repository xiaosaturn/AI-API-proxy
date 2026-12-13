ALTER TABLE model_prices
    ADD COLUMN IF NOT EXISTS price_type text NOT NULL DEFAULT 'text',
    ADD COLUMN IF NOT EXISTS image_size text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS image_quality text NOT NULL DEFAULT '';

UPDATE model_prices
SET price_type='image',
    image_size=CASE WHEN image_size='' THEN '1024x1024' ELSE image_size END,
    image_quality=CASE WHEN image_quality='' THEN 'medium' ELSE image_quality END
WHERE image_per_unit_microusd > 0;

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conname='model_prices_price_shape_check'
          AND conrelid='model_prices'::regclass
    ) THEN
        ALTER TABLE model_prices
            ADD CONSTRAINT model_prices_price_shape_check CHECK (
                (price_type='text' AND image_per_unit_microusd=0 AND image_size='' AND image_quality='')
                OR
                (price_type='image' AND image_per_unit_microusd>0
                    AND image_size IN ('1024x1024','1536x1024','1024x1536','2048x2048','2048x1152','3840x2160','2160x3840')
                    AND image_quality IN ('low','medium','high'))
            );
    END IF;
END $$;

CREATE INDEX IF NOT EXISTS model_prices_active_text_lookup_idx
    ON model_prices(model, created_at DESC)
    WHERE active=true AND price_type='text';

CREATE INDEX IF NOT EXISTS model_prices_active_image_lookup_idx
    ON model_prices(model, image_size, image_quality, created_at DESC)
    WHERE active=true AND price_type='image';

ALTER TABLE single_use_image_keys
    DROP CONSTRAINT IF EXISTS single_use_image_keys_image_size_check,
    DROP CONSTRAINT IF EXISTS single_use_image_keys_quality_check,
    DROP CONSTRAINT IF EXISTS single_use_image_keys_image_count_check,
    DROP CONSTRAINT IF EXISTS single_use_image_keys_output_format_check;

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conname='single_use_image_keys_image_spec_check'
          AND conrelid='single_use_image_keys'::regclass
    ) THEN
        ALTER TABLE single_use_image_keys
            ADD CONSTRAINT single_use_image_keys_image_spec_check CHECK (
                image_size IN ('1024x1024','1536x1024','1024x1536','2048x2048','2048x1152','3840x2160','2160x3840')
                AND quality IN ('low','medium','high')
                AND image_count BETWEEN 1 AND 10
                AND output_format IN ('png','jpeg','webp')
            );
    END IF;
END $$;
