-- OpenAI Standard pricing catalog, verified 2026-08-23.
-- Sources:
-- https://developers.openai.com/api/docs/pricing
-- https://developers.openai.com/api/docs/guides/image-generation#calculating-costs
--
-- Base prices are replaced while an existing global multiplier is preserved.
-- Models without a cached-input discount use their ordinary input rate so a
-- cached token can never be billed as free if an upstream reports one.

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
        ('gpt-5.6',                  4000000::bigint,   400000::bigint,  20000000::bigint, 272000::bigint,  8000000::bigint,   800000::bigint,  30000000::bigint),
        ('gpt-5.6-sol',              4000000,            400000,          20000000,         272000,          8000000,            800000,          30000000),
        ('gpt-5.6-terra',            2000000,            200000,          12000000,         272000,          4000000,            400000,          18000000),
        ('gpt-5.6-luna',              200000,             20000,           1200000,         272000,           400000,             40000,           1800000),
        ('gpt-5.5',                  5000000,            500000,          30000000,         272000,         10000000,           1000000,          45000000),
        ('gpt-5.5-pro',             30000000,          30000000,         180000000,         272000,         60000000,          60000000,         270000000),
        ('gpt-5.4',                  2500000,            250000,          15000000,         272000,          5000000,            500000,          22500000),
        ('gpt-5.4-mini',              750000,             75000,           4500000,              0,                0,                 0,                 0),
        ('gpt-5.4-nano',              200000,             20000,           1250000,              0,                0,                 0,                 0),
        ('gpt-5.4-pro',             30000000,          30000000,         180000000,         272000,         60000000,          60000000,         270000000),
        ('gpt-5.2',                  1750000,            175000,          14000000,              0,                0,                 0,                 0),
        ('gpt-5.2-pro',             21000000,          21000000,         168000000,              0,                0,                 0,                 0),
        ('gpt-5.1',                  1250000,            125000,          10000000,              0,                0,                 0,                 0),
        ('gpt-5',                    1250000,            125000,          10000000,              0,                0,                 0,                 0),
        ('gpt-5-mini',                250000,             25000,           2000000,              0,                0,                 0,                 0),
        ('gpt-5-nano',                 50000,              5000,            400000,              0,                0,                 0,                 0),
        ('gpt-5-pro',               15000000,          15000000,         120000000,              0,                0,                 0,                 0),
        ('gpt-4.1',                  2000000,            500000,           8000000,              0,                0,                 0,                 0),
        ('gpt-4.1-mini',              400000,            100000,           1600000,              0,                0,                 0,                 0),
        ('gpt-4.1-nano',              100000,             25000,            400000,              0,                0,                 0,                 0),
        ('gpt-4o',                   2500000,           1250000,          10000000,              0,                0,                 0,                 0),
        ('gpt-4o-2024-05-13',        5000000,           5000000,          15000000,              0,                0,                 0,                 0),
        ('gpt-4o-mini',               150000,             75000,            600000,              0,                0,                 0,                 0),
        ('o1',                      15000000,           7500000,          60000000,              0,                0,                 0,                 0),
        ('o1-pro',                 150000000,         150000000,         600000000,              0,                0,                 0,                 0),
        ('o3-pro',                  20000000,          20000000,          80000000,              0,                0,                 0,                 0),
        ('o3',                       2000000,            500000,           8000000,              0,                0,                 0,                 0),
        ('o4-mini',                  1100000,            275000,           4400000,              0,                0,                 0,                 0),
        ('o3-mini',                  1100000,            550000,           4400000,              0,                0,                 0,                 0),
        ('gpt-4-turbo',             10000000,          10000000,          30000000,              0,                0,                 0,                 0),
        ('gpt-4-turbo-2024-04-09',  10000000,          10000000,          30000000,              0,                0,                 0,                 0),
        ('gpt-4',                   30000000,          30000000,          60000000,              0,                0,                 0,                 0),
        ('gpt-4-0613',              30000000,          30000000,          60000000,              0,                0,                 0,                 0),
        ('gpt-3.5-turbo',             500000,            500000,           1500000,              0,                0,                 0,                 0),
        ('gpt-3.5-turbo-0125',        500000,            500000,           1500000,              0,                0,                 0,                 0),
        ('gpt-3.5-turbo-1106',       1000000,           1000000,           2000000,              0,                0,                 0,                 0),
        ('chat-latest',              5000000,            500000,          30000000,              0,                0,                 0,                 0),
        ('gpt-5.3-codex',            1750000,            175000,          14000000,              0,                0,                 0,                 0),
        ('gpt-5-search-api',         1250000,            125000,          10000000,              0,                0,                 0,                 0)
),
previous AS MATERIALIZED (
    SELECT p.model, p.multiplier_ppm
    FROM model_prices p
    JOIN official o ON o.model = p.model
    WHERE p.price_type = 'text' AND p.active = true
),
deactivated AS (
    UPDATE model_prices p
    SET active = false
    FROM official o
    WHERE p.model = o.model AND p.price_type = 'text' AND p.active = true
    RETURNING p.id
)
INSERT INTO model_prices(
    model, price_type, input_per_million_microusd, cached_input_per_million_microusd,
    output_per_million_microusd, long_context_threshold_tokens,
    long_context_input_per_million_microusd, long_context_cached_input_per_million_microusd,
    long_context_output_per_million_microusd, image_per_unit_microusd,
    image_size, image_quality, multiplier_ppm, active
)
SELECT
    o.model, 'text', o.input_price, o.cached_input_price, o.output_price,
    o.long_threshold, o.long_input_price, o.long_cached_input_price, o.long_output_price,
    0, '', '', COALESCE(p.multiplier_ppm, 1000000), true
FROM official o
LEFT JOIN previous p ON p.model = o.model
WHERE (SELECT count(*) FROM deactivated) >= 0;

-- Per-image values below are the official output-cost estimates for the three
-- comparison resolutions. Text prompt and edit-input image tokens are not
-- included in OpenAI's per-image estimate.
WITH official(model, image_size, image_quality, image_price) AS (
    VALUES
        ('gpt-image-2',          '1024x1024', 'low',      6000::bigint),
        ('gpt-image-2',          '1024x1024', 'medium',  53000::bigint),
        ('gpt-image-2',          '1024x1024', 'high',   211000::bigint),
        ('gpt-image-2',          '1024x1536', 'low',      5000::bigint),
        ('gpt-image-2',          '1024x1536', 'medium',  41000::bigint),
        ('gpt-image-2',          '1024x1536', 'high',   165000::bigint),
        ('gpt-image-2',          '1536x1024', 'low',      5000::bigint),
        ('gpt-image-2',          '1536x1024', 'medium',  41000::bigint),
        ('gpt-image-2',          '1536x1024', 'high',   165000::bigint),

        ('gpt-image-1.5',        '1024x1024', 'low',      9000::bigint),
        ('gpt-image-1.5',        '1024x1024', 'medium',  34000::bigint),
        ('gpt-image-1.5',        '1024x1024', 'high',   133000::bigint),
        ('gpt-image-1.5',        '1024x1536', 'low',     13000::bigint),
        ('gpt-image-1.5',        '1024x1536', 'medium',  50000::bigint),
        ('gpt-image-1.5',        '1024x1536', 'high',   200000::bigint),
        ('gpt-image-1.5',        '1536x1024', 'low',     13000::bigint),
        ('gpt-image-1.5',        '1536x1024', 'medium',  50000::bigint),
        ('gpt-image-1.5',        '1536x1024', 'high',   200000::bigint),

        ('gpt-image-1',          '1024x1024', 'low',     11000::bigint),
        ('gpt-image-1',          '1024x1024', 'medium',  42000::bigint),
        ('gpt-image-1',          '1024x1024', 'high',   167000::bigint),
        ('gpt-image-1',          '1024x1536', 'low',     16000::bigint),
        ('gpt-image-1',          '1024x1536', 'medium',  63000::bigint),
        ('gpt-image-1',          '1024x1536', 'high',   250000::bigint),
        ('gpt-image-1',          '1536x1024', 'low',     16000::bigint),
        ('gpt-image-1',          '1536x1024', 'medium',  63000::bigint),
        ('gpt-image-1',          '1536x1024', 'high',   250000::bigint),

        ('gpt-image-1-mini',     '1024x1024', 'low',      5000::bigint),
        ('gpt-image-1-mini',     '1024x1024', 'medium',  11000::bigint),
        ('gpt-image-1-mini',     '1024x1024', 'high',    36000::bigint),
        ('gpt-image-1-mini',     '1024x1536', 'low',      6000::bigint),
        ('gpt-image-1-mini',     '1024x1536', 'medium',  15000::bigint),
        ('gpt-image-1-mini',     '1024x1536', 'high',    52000::bigint),
        ('gpt-image-1-mini',     '1536x1024', 'low',      6000::bigint),
        ('gpt-image-1-mini',     '1536x1024', 'medium',  15000::bigint),
        ('gpt-image-1-mini',     '1536x1024', 'high',    52000::bigint),

        ('chatgpt-image-latest', '1024x1024', 'low',      9000::bigint),
        ('chatgpt-image-latest', '1024x1024', 'medium',  34000::bigint),
        ('chatgpt-image-latest', '1024x1024', 'high',   133000::bigint),
        ('chatgpt-image-latest', '1024x1536', 'low',     13000::bigint),
        ('chatgpt-image-latest', '1024x1536', 'medium',  50000::bigint),
        ('chatgpt-image-latest', '1024x1536', 'high',   200000::bigint),
        ('chatgpt-image-latest', '1536x1024', 'low',     13000::bigint),
        ('chatgpt-image-latest', '1536x1024', 'medium',  50000::bigint),
        ('chatgpt-image-latest', '1536x1024', 'high',   200000::bigint)
),
previous AS MATERIALIZED (
    SELECT p.model, p.image_size, p.image_quality, p.multiplier_ppm
    FROM model_prices p
    JOIN official o
      ON o.model = p.model AND o.image_size = p.image_size AND o.image_quality = p.image_quality
    WHERE p.price_type = 'image' AND p.active = true
),
deactivated AS (
    UPDATE model_prices p
    SET active = false
    WHERE p.price_type = 'image'
      AND p.active = true
      AND p.model IN ('gpt-image-2', 'gpt-image-1.5', 'gpt-image-1', 'gpt-image-1-mini', 'chatgpt-image-latest')
    RETURNING p.id
)
INSERT INTO model_prices(
    model, price_type, input_per_million_microusd, cached_input_per_million_microusd,
    output_per_million_microusd, long_context_threshold_tokens,
    long_context_input_per_million_microusd, long_context_cached_input_per_million_microusd,
    long_context_output_per_million_microusd, image_per_unit_microusd,
    image_size, image_quality, multiplier_ppm, active, created_at
)
SELECT
    o.model, 'image', 0, 0, 0, 0, 0, 0, 0, o.image_price,
    o.image_size, o.image_quality, COALESCE(p.multiplier_ppm, 1000000), true,
    statement_timestamp() + row_number() OVER (ORDER BY o.model, o.image_size, o.image_quality) * interval '1 microsecond'
FROM official o
LEFT JOIN previous p
  ON p.model = o.model AND p.image_size = o.image_size AND p.image_quality = o.image_quality
WHERE (SELECT count(*) FROM deactivated) >= 0;
