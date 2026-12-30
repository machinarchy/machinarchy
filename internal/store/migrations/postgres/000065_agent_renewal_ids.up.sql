-- A renewal that is sent again is ignored (ADR-134 §1, 161.10). renewal_ids are
-- the last 128 renewals and stream opens that were taken, as ",hash,hash," of
-- their request IDs: 2177 characters at most. At the shortest heartbeat the
-- renewals of the 4 minutes in which one message is accepted are 48 of them.
ALTER TABLE agents ADD COLUMN renewal_ids TEXT NOT NULL DEFAULT '';
