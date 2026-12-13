CREATE TABLE IF NOT EXISTS api_call_logs (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id uuid REFERENCES users(id) ON DELETE SET NULL,
    api_key_id uuid REFERENCES api_keys(id) ON DELETE SET NULL,
    request_id uuid REFERENCES requests(id) ON DELETE SET NULL,
    method text NOT NULL,
    endpoint text NOT NULL,
    model text NOT NULL DEFAULT '',
    status text NOT NULL CHECK (status IN ('success', 'failed')),
    http_status integer NOT NULL CHECK (http_status BETWEEN 100 AND 599),
    error_code text NOT NULL DEFAULT '',
    latency_ms bigint NOT NULL CHECK (latency_ms >= 0),
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS api_call_logs_created_idx
    ON api_call_logs(created_at DESC);
CREATE INDEX IF NOT EXISTS api_call_logs_status_created_idx
    ON api_call_logs(status, created_at DESC);
CREATE INDEX IF NOT EXISTS api_call_logs_user_created_idx
    ON api_call_logs(user_id, created_at DESC);
CREATE INDEX IF NOT EXISTS api_call_logs_key_created_idx
    ON api_call_logs(api_key_id, created_at DESC);
CREATE INDEX IF NOT EXISTS api_call_logs_request_idx
    ON api_call_logs(request_id)
    WHERE request_id IS NOT NULL;
