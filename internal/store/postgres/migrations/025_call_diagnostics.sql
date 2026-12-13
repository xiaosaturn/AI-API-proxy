ALTER TABLE api_call_logs ADD COLUMN diagnostics jsonb;

CREATE INDEX IF NOT EXISTS idx_requests_stale_reserved
    ON requests(created_at,id) WHERE status='reserved';
