-- Anthropic Standard pricing, in micro-USD per million tokens.
-- https://platform.claude.com/docs/en/models/sonnet-5-5/overview
-- Use the cache-read rate in the existing cached input column.

INSERT INTO model_prices (
    model,
    price_type,
    input_per_million_microusd,
    cached_input_per_million_microusd,
    output_per_million_microusd
)
VALUES ('claude-sonnet-5-5', 'text', 2000000, 100000, 10000000)
ON CONFLICT (model, price_type, image_size, image_quality) WHERE active=true
DO NOTHING;
