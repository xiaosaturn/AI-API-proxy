ALTER TABLE model_prices
    ADD COLUMN IF NOT EXISTS multiplier_ppm bigint NOT NULL DEFAULT 1000000;

ALTER TABLE model_prices
    DROP CONSTRAINT IF EXISTS model_prices_multiplier_ppm_check;

ALTER TABLE model_prices
    ADD CONSTRAINT model_prices_multiplier_ppm_check
    CHECK (multiplier_ppm BETWEEN 1 AND 100000000);
