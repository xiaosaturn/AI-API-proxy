ALTER TABLE openai_channel
    ADD COLUMN IF NOT EXISTS base_url text;

UPDATE openai_channel
SET base_url = 'https://api.openai.com/v1'
WHERE base_url IS NULL OR btrim(base_url) = '';

ALTER TABLE openai_channel
    ALTER COLUMN base_url SET DEFAULT 'https://api.openai.com/v1',
    ALTER COLUMN base_url SET NOT NULL;
