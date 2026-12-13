-- Anthropic Claude standard token pricing, verified 2026-09-23.
-- Source: https://platform.claude.com/docs/en/about-claude/pricing
-- Values are micro-USD per million tokens. The current price schema stores
-- base input, cache-read input, and output rates; cache-write rates are not
-- represented as a separate column yet.

WITH official(model, input_price, cached_input_price, output_price) AS (
    VALUES
        ('claude-sonnet-4-6', 3000000::bigint, 300000::bigint, 15000000::bigint),
        ('claude-opus-4-6',   5000000::bigint, 500000::bigint, 25000000::bigint),
        ('claude-sonnet-5',   2000000::bigint, 200000::bigint, 10000000::bigint),
        ('claude-opus-4-7',   5000000::bigint, 500000::bigint, 25000000::bigint),
        ('claude-fable-5',   10000000::bigint,1000000::bigint, 50000000::bigint),
        ('claude-opus-5',     5000000::bigint, 500000::bigint, 25000000::bigint),
        ('claude-fable-5-1', 10000000::bigint,  250000::bigint, 50000000::bigint),
        ('claude-opus-5-5',   4000000::bigint,  200000::bigint, 20000000::bigint),
        ('claude-opus-4-8',   5000000::bigint, 500000::bigint, 25000000::bigint)
), existing AS (
    SELECT p.model, p.multiplier_ppm
    FROM model_prices p
    JOIN official o ON o.model = p.model
    WHERE p.price_type = 'text' AND p.active = true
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
    0,
    0,
    0,
    0,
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
