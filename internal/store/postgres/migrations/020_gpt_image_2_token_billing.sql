-- GPT Image 2 standard synchronous rates published by OpenAI:
-- text input $5/M, cached text input $1.25/M, image output $30/M.
-- Existing per-image values remain as compatibility fallbacks for upstreams
-- that neither return usage nor support the official output-token estimate.
UPDATE model_prices
SET input_per_million_microusd = 5000000,
    cached_input_per_million_microusd = 1250000,
    output_per_million_microusd = 30000000
WHERE model = 'gpt-image-2'
  AND price_type = 'image'
  AND active = true;

ALTER TABLE requests
    DROP CONSTRAINT IF EXISTS requests_billing_source_check;

ALTER TABLE requests
    ADD CONSTRAINT requests_billing_source_check CHECK (billing_source IN (
        'legacy',
        'pending',
        'no_charge',
        'token_usage',
        'token_and_image',
        'image_only',
        'fixed_image',
        'image_token_usage',
        'image_token_estimate',
        'manual'
    ));
