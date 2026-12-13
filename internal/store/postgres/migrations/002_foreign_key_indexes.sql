CREATE INDEX IF NOT EXISTS invitations_created_by_idx
    ON invitations(created_by)
    WHERE created_by IS NOT NULL;

CREATE INDEX IF NOT EXISTS requests_api_key_idx
    ON requests(api_key_id);

CREATE INDEX IF NOT EXISTS ledger_request_idx
    ON ledger_entries(request_id)
    WHERE request_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS ledger_created_by_idx
    ON ledger_entries(created_by)
    WHERE created_by IS NOT NULL;

CREATE INDEX IF NOT EXISTS audit_actor_idx
    ON audit_logs(actor_user_id)
    WHERE actor_user_id IS NOT NULL;
