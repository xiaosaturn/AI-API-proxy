-- Request-specific review history, queried only when an administrator opens it.
CREATE INDEX IF NOT EXISTS audit_logs_request_history_idx
    ON audit_logs(target_id, created_at DESC, id DESC)
    WHERE target_type = 'request';
