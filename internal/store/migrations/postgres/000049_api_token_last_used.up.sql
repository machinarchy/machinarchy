-- When an API token last authenticated a request (102.3). NULL = never used.
-- Written at most once a minute per token, so it is a hint, not an audit record.
ALTER TABLE api_tokens ADD COLUMN last_used_at TEXT;
