-- Unobserved stages and historical rows stay NULL. A measured zero is valid.
ALTER TABLE usage_logs
    ADD COLUMN IF NOT EXISTS ingress_body_bytes BIGINT,
    ADD COLUMN IF NOT EXISTS ingress_read_ms INTEGER,
    ADD COLUMN IF NOT EXISTS slot_wait_ms INTEGER,
    ADD COLUMN IF NOT EXISTS prior_attempts_ms INTEGER,
    ADD COLUMN IF NOT EXISTS upstream_acquire_ms INTEGER,
    ADD COLUMN IF NOT EXISTS upstream_write_ms INTEGER,
    ADD COLUMN IF NOT EXISTS upstream_first_output_ms INTEGER,
    ADD COLUMN IF NOT EXISTS gateway_first_output_ms INTEGER,
    ADD COLUMN IF NOT EXISTS upstream_attempt_count SMALLINT,
    ADD COLUMN IF NOT EXISTS stream_outcome SMALLINT;

COMMENT ON COLUMN usage_logs.upstream_first_output_ms IS
    'Final request write completion to the first upstream content observed by the gateway';
COMMENT ON COLUMN usage_logs.gateway_first_output_ms IS
    'Gateway ingress (WS message received) to first content flushed downstream';
COMMENT ON COLUMN usage_logs.stream_outcome IS
    '1 completed, 2 interrupted, 3 upstream failure, 4 client disconnected';
