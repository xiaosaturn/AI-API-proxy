CREATE INDEX IF NOT EXISTS requests_completed_token_stats_idx
    ON requests(created_at, model)
    INCLUDE (user_id, input_tokens, cached_input_tokens, output_tokens, cost_microusd)
    WHERE status='completed';
