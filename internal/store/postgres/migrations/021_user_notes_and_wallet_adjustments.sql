ALTER TABLE users
    ADD COLUMN IF NOT EXISTS note text NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS ledger_manual_created_cursor_idx
    ON ledger_entries(created_at DESC, id DESC)
    WHERE kind IN ('credit', 'debit');

CREATE INDEX IF NOT EXISTS ledger_manual_user_created_cursor_idx
    ON ledger_entries(user_id, created_at DESC, id DESC)
    WHERE kind IN ('credit', 'debit');
