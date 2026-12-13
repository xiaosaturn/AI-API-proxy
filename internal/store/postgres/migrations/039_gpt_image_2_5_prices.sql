-- GPT Image 2.5, direct Images API. Both variants have the same rates.
-- https://developers.openai.com/api/docs/guides/image-generation#cost-and-latency
-- The local CPA accepts the short name. Each unit fallback is the reference
-- canvas output-token estimate at $30/M, excluding text and image inputs.
-- Keep existing prices (including intentionally disabled rows) untouched.
WITH specs(size, quality, output_tokens) AS (
    VALUES
        ('1024x1024', 'low', 196), ('1024x1024', 'medium', 439), ('1024x1024', 'high', 1756),
        ('1024x1536', 'low', 158), ('1024x1536', 'medium', 343), ('1024x1536', 'high', 1372),
        ('1536x1024', 'low', 158), ('1536x1024', 'medium', 343), ('1536x1024', 'high', 1372)
)
INSERT INTO model_prices (
    model, price_type, image_size, image_quality, image_per_unit_microusd,
    input_per_million_microusd, cached_input_per_million_microusd, output_per_million_microusd, created_at
)
SELECT 'gpt-image-2.5', 'image', size, quality, output_tokens * 30, 5000000, 1250000, 30000000,
       statement_timestamp() + row_number() OVER (ORDER BY size, quality) * interval '1 microsecond'
FROM specs s
WHERE NOT EXISTS (
    SELECT 1 FROM model_prices p
    WHERE p.model='gpt-image-2.5' AND p.price_type='image'
      AND p.image_size=s.size AND p.image_quality=s.quality
)
ON CONFLICT (model, price_type, image_size, image_quality) WHERE active=true DO NOTHING;
