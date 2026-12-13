DROP INDEX IF EXISTS requests_user_created_idx;
DROP INDEX IF EXISTS requests_status_idx;
DROP INDEX IF EXISTS audit_created_idx;
DROP INDEX IF EXISTS audit_actor_idx;

CREATE INDEX IF NOT EXISTS requests_created_cursor_idx
    ON requests(created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS requests_user_created_cursor_idx
    ON requests(user_id, created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS requests_status_created_cursor_idx
    ON requests(status, created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS requests_model_created_cursor_idx
    ON requests(model, created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS requests_endpoint_created_cursor_idx
    ON requests(endpoint, created_at DESC, id DESC);

CREATE INDEX IF NOT EXISTS audit_created_cursor_idx
    ON audit_logs(created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS audit_actor_created_cursor_idx
    ON audit_logs(actor_user_id, created_at DESC, id DESC)
    WHERE actor_user_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS audit_action_created_cursor_idx
    ON audit_logs(action, created_at DESC, id DESC);
