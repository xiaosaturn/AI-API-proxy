-- OpenAI Standard pricing for GPT-6 Sol and GPT-6 Luna, verified 2026-09-23.
-- Sources:
-- https://developers.openai.com/api/docs/pricing
-- https://developers.openai.com/api/docs/models/gpt-6-sol
-- https://developers.openai.com/api/docs/models/gpt-6-luna
--
-- Prices are stored as micro-USD per million tokens. Do not replace an
-- administrator's existing active price for either model; this migration only
-- adds a missing catalog entry.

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
        ('gpt-6-sol', 2000000::bigint, 200000::bigint, 10000000::bigint,
            272000::bigint, 4000000::bigint, 400000::bigint, 15000000::bigint),
        ('gpt-6-luna', 100000::bigint, 10000::bigint, 500000::bigint,
            272000::bigint, 200000::bigint, 20000::bigint, 750000::bigint)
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
    1000000,
    true
FROM official o
WHERE NOT EXISTS (
    SELECT 1
    FROM model_prices p
    WHERE p.model = o.model
      AND p.price_type = 'text'
      AND p.active = true
);
