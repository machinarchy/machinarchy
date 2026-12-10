-- A second approval after a rollout's canary (ADR-087 §4). Existing rollouts
-- keep their single approval.
ALTER TABLE config_rollouts ADD COLUMN two_stages INTEGER NOT NULL DEFAULT 0;
ALTER TABLE config_rollouts ADD COLUMN created_by_user_id INTEGER NOT NULL DEFAULT 0;
ALTER TABLE config_rollouts ADD COLUMN second_approval TEXT NOT NULL DEFAULT 'null';
