ALTER TABLE openai_channels
    ADD COLUMN IF NOT EXISTS weight integer NOT NULL DEFAULT 100;

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conname='openai_channels_weight_check'
          AND conrelid='openai_channels'::regclass
    ) THEN
        ALTER TABLE openai_channels
            ADD CONSTRAINT openai_channels_weight_check
            CHECK (weight BETWEEN 0 AND 1000);
    END IF;
END $$;
