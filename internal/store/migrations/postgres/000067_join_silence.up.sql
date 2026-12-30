-- What joins that would replace a host have seen of its silence (ADR-129 §3):
-- since when their checks got no answer, and the last one that looked.
ALTER TABLE join_hosts ADD COLUMN silent_since TEXT;
ALTER TABLE join_hosts ADD COLUMN silent_seen_at TEXT;
