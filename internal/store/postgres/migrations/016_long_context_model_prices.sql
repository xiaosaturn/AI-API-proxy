ALTER TABLE model_prices
    ADD COLUMN IF NOT EXISTS long_context_threshold_tokens bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS long_context_input_per_million_microusd bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS long_context_cached_input_per_million_microusd bigint NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS long_context_output_per_million_microusd bigint NOT NULL DEFAULT 0;

ALTER TABLE model_prices
    DROP CONSTRAINT IF EXISTS model_prices_long_context_shape_check;

ALTER TABLE model_prices
    ADD CONSTRAINT model_prices_long_context_shape_check CHECK (
        (
            long_context_threshold_tokens = 0
            AND long_context_input_per_million_microusd = 0
            AND long_context_cached_input_per_million_microusd = 0
            AND long_context_output_per_million_microusd = 0
        )
        OR
        (
            price_type = 'text'
            AND long_context_threshold_tokens > 0
            AND long_context_input_per_million_microusd > 0
            AND long_context_cached_input_per_million_microusd > 0
            AND long_context_output_per_million_microusd > 0
        )
    );
