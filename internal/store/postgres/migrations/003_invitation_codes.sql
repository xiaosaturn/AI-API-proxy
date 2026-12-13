ALTER TABLE invitations
    ADD COLUMN IF NOT EXISTS code_ciphertext text;

CREATE INDEX IF NOT EXISTS invitations_created_idx
    ON invitations(created_at DESC);
