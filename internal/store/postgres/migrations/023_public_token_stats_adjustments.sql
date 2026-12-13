CREATE TABLE IF NOT EXISTS public_token_stats_adjustments (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    total_tokens bigint NOT NULL DEFAULT 0 CHECK (total_tokens BETWEEN 0 AND 9000000000000000),
    today_tokens bigint NOT NULL DEFAULT 0 CHECK (today_tokens BETWEEN 0 AND 9000000000000000),
    official_cost_microusd bigint NOT NULL DEFAULT 0 CHECK (official_cost_microusd BETWEEN 0 AND 9000000000000000),
    users_with_usage bigint NOT NULL DEFAULT 0 CHECK (users_with_usage BETWEEN 0 AND 9000000000000000),
    completed_requests bigint NOT NULL DEFAULT 0 CHECK (completed_requests BETWEEN 0 AND 9000000000000000),
    updated_by uuid REFERENCES users(id),
    updated_at timestamptz NOT NULL DEFAULT now()
);

INSERT INTO public_token_stats_adjustments(singleton)
VALUES(true)
ON CONFLICT(singleton) DO NOTHING;
