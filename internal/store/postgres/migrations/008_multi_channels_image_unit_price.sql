CREATE TABLE IF NOT EXISTS openai_channels (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name text NOT NULL UNIQUE CHECK (char_length(name) BETWEEN 2 AND 80),
    api_key_ciphertext text NOT NULL,
    key_hint text NOT NULL,
    base_url text NOT NULL,
    enabled boolean NOT NULL DEFAULT true,
    priority integer NOT NULL DEFAULT 100 CHECK (priority BETWEEN 1 AND 10000),
    model_allowlist text[] NOT NULL DEFAULT '{}',
    last_checked_at timestamptz,
    last_healthy boolean NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

INSERT INTO openai_channels(name,api_key_ciphertext,key_hint,base_url,enabled,priority,last_checked_at,last_healthy,created_at,updated_at)
SELECT '默认渠道',api_key_ciphertext,key_hint,base_url,enabled,100,last_checked_at,last_healthy,updated_at,updated_at
FROM openai_channel
WHERE singleton=true
  AND NOT EXISTS (SELECT 1 FROM openai_channels);

CREATE INDEX IF NOT EXISTS openai_channels_enabled_priority_idx
    ON openai_channels(priority, created_at)
    WHERE enabled=true;

ALTER TABLE model_prices
    ADD COLUMN IF NOT EXISTS image_per_unit_microusd bigint NOT NULL DEFAULT 0;

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conname='model_prices_image_per_unit_microusd_check'
          AND conrelid='model_prices'::regclass
    ) THEN
        ALTER TABLE model_prices
            ADD CONSTRAINT model_prices_image_per_unit_microusd_check
            CHECK (image_per_unit_microusd >= 0);
    END IF;
END $$;

ALTER TABLE requests
    ADD COLUMN IF NOT EXISTS upstream_channel_id uuid;

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conname='requests_upstream_channel_id_fkey'
          AND conrelid='requests'::regclass
    ) THEN
        ALTER TABLE requests
            ADD CONSTRAINT requests_upstream_channel_id_fkey
            FOREIGN KEY (upstream_channel_id) REFERENCES openai_channels(id) ON DELETE SET NULL;
    END IF;
END $$;

CREATE INDEX IF NOT EXISTS requests_upstream_channel_idx
    ON requests(upstream_channel_id)
    WHERE upstream_channel_id IS NOT NULL;
