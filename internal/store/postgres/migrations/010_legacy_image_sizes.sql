ALTER TABLE model_prices
    DROP CONSTRAINT IF EXISTS model_prices_price_shape_check;

ALTER TABLE model_prices
    ADD CONSTRAINT model_prices_price_shape_check CHECK (
        (price_type='text' AND image_per_unit_microusd=0 AND image_size='' AND image_quality='')
        OR
        (price_type='image' AND image_per_unit_microusd>0
            AND image_size IN ('256x256','512x512','1024x1024','1536x1024','1024x1536','2048x2048','2048x1152','3840x2160','2160x3840')
            AND image_quality IN ('low','medium','high'))
    );
