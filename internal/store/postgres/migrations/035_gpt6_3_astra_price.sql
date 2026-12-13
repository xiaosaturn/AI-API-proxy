-- OpenAI Standard text pricing, in micro-USD per million tokens.
-- https://developers.openai.com/api/docs/models/gpt-6.3-astra
-- The cached input columns use the cache-read rate.

INSERT INTO model_prices (
    model,
    price_type,
    input_per_million_microusd,
    cached_input_per_million_microusd,
    output_per_million_microusd,
    long_context_threshold_tokens,
    long_context_input_per_million_microusd,
    long_context_cached_input_per_million_microusd,
    long_context_output_per_million_microusd
)
VALUES ('gpt-6.3-astra', 'text', 8000000, 400000, 40000000, 272000, 16000000, 800000, 60000000)
ON CONFLICT (model, price_type, image_size, image_quality) WHERE active=true
DO NOTHING;
