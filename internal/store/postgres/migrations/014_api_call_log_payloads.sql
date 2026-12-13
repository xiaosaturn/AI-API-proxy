ALTER TABLE api_call_logs
    ADD COLUMN IF NOT EXISTS request_body text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS response_body text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS request_truncated boolean NOT NULL DEFAULT false,
    ADD COLUMN IF NOT EXISTS response_truncated boolean NOT NULL DEFAULT false;
