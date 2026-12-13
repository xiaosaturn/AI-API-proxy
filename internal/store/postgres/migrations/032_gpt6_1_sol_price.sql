-- OpenAI Standard pricing for GPT-6.1 Sol, verified 2026-10-13.
-- Sources:
-- https://developers.openai.com/api/docs/pricing
-- https://developers.openai.com/api/docs/models/gpt-6.1-sol
--
-- Prices are stored as micro-USD per million tokens. The current schema has
-- one cached-input price field and does not represent cache-write pricing as a
-- separate column, so cached_input uses the official cached-input price.
-- Do not replace an administrator's existing active price; this migration only
-- adds a missing catalog entry and preserves an existing multiplier if present.

WITH official(
    model,
    input_price,
    cached_input_price,
    output_price,
    long_threshold,
    long_input_price,
    long_cached_input_price,
    long_output_price
) AS (
    VALUES
        ('gpt-6.1-sol', 2000000::bigint, 100000::bigint, 10000000::bigint,
            272000::bigint, 4000000::bigint, 200000::bigint, 15000000::bigint)
), existing AS (
    SELECT p.model, p.multiplier_ppm
    FROM model_prices p
    JOIN official o ON o.model = p.model
    WHERE p.price_type = 'text'
      AND p.active = true
)
INSERT INTO model_prices(
    model,
    price_type,
    input_per_million_microusd,
    cached_input_per_million_microusd,
    output_per_million_microusd,
    long_context_threshold_tokens,
    long_context_input_per_million_microusd,
    long_context_cached_input_per_million_microusd,
    long_context_output_per_million_microusd,
    image_per_unit_microusd,
    image_size,
    image_quality,
    multiplier_ppm,
    active
)
SELECT
    o.model,
    'text',
    o.input_price,
    o.cached_input_price,
    o.output_price,
    o.long_threshold,
    o.long_input_price,
    o.long_cached_input_price,
    o.long_output_price,
    0,
    '',
    '',
    COALESCE(e.multiplier_ppm, 1000000),
    true
FROM official o
LEFT JOIN existing e ON e.model = o.model
WHERE NOT EXISTS (
    SELECT 1
    FROM model_prices p
    WHERE p.model = o.model
      AND p.price_type = 'text'
      AND p.active = true
);
