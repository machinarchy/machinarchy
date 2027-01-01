-- The way in of a join token (ADR-129 §2), fixed when it is made: a later edit
-- of its access entry turns no SSH token into one for agents, or the reverse.
-- All tokens made before are for SSH.
ALTER TABLE join_tokens ADD COLUMN connector TEXT NOT NULL DEFAULT 'ssh' CHECK (connector IN ('ssh', 'agent'));
