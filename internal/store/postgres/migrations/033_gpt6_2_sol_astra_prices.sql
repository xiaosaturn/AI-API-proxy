-- OpenAI Standard pricing for GPT-6.2 Sol and Astra, verified 2026-11-19.
-- Sources:
-- https://developers.openai.com/api/docs/models/gpt-6.2-sol
-- https://developers.openai.com/api/docs/models/gpt-6.2-astra
-- Values are micro-USD per million tokens. The current schema does not store
-- cache-write prices separately. Preserve administrator-defined active prices.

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
        ('gpt-6.2-sol', 2000000::bigint, 100000::bigint, 10000000::bigint,
            272000::bigint, 4000000::bigint, 200000::bigint, 15000000::bigint),
        ('gpt-6.2-astra', 8000000::bigint, 400000::bigint, 40000000::bigint,
            272000::bigint, 16000000::bigint, 800000::bigint, 60000000::bigint)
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
