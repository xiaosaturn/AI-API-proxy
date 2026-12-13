DROP INDEX IF EXISTS api_call_logs_created_idx;
DROP INDEX IF EXISTS api_call_logs_status_created_idx;

CREATE INDEX IF NOT EXISTS api_call_logs_created_cursor_idx
    ON api_call_logs(created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS api_call_logs_status_created_cursor_idx
    ON api_call_logs(status, created_at DESC, id DESC);
