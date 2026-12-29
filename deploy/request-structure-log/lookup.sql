-- 已授权分组的 shape_data 可能包含指令原文。仅分析用量时可从 SELECT 中移除该列。
-- 将 env、UTC 毫秒起止时间和后台完整请求 ID 替换成目标值。
-- 查运维错误时将 request_id = ... 改成 ops_request_id = ...。
WITH candidates AS (
    SELECT *
    FROM analysis.request_shapes_v1
    WHERE env = 'production' AND origin = 'user'
      AND trace_start_ms >= 1797548400000 AND trace_start_ms < 1797552000000
), matched AS (
    SELECT DISTINCT trace_id
    FROM candidates
    WHERE request_id = 'client:57cb9caa-b141-4a7d-9a17-6f2c74a2b7d6'
), ranked AS (
    SELECT c.*, ROW_NUMBER() OVER (
        PARTITION BY c.trace_id, c.attempt_no ORDER BY c.export_ms DESC
    ) AS rn
    FROM candidates c
    JOIN matched m ON c.trace_id = m.trace_id
)
SELECT trace_id, attempt_no, last_attempt_no, final_attempt_no, boundary,
       request_id, ops_request_id, upstream_request_id, api_key_id, account_id, group_id, gateway_version,
       model, prompt_cache_key, session_id, previous_response_id, response_id,
       stream, response_transport, http_status, terminal, terminal_event,
       start_ms, headers_ms, first_output_ms, first_visible_ms, end_ms,
       upstream_input_tokens, upstream_cached_tokens, upstream_output_tokens,
       client_input_tokens, client_cached_tokens, client_output_tokens,
       capture_state, response_capture_state, shape_data, response_shape_data
FROM ranked
WHERE rn = 1
ORDER BY trace_start_ms, trace_id, attempt_no
