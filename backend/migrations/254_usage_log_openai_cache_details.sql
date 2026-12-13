ALTER TABLE usage_logs
    ADD COLUMN IF NOT EXISTS openai_cache_details JSONB;

COMMENT ON COLUMN usage_logs.openai_cache_details IS
    'Admin-only OpenAI cache attribution and subsidy data. NULL for requests without details.';
