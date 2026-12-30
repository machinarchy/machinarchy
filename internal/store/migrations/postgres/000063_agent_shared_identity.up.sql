-- One agent identity on two machines is noticed (ADR-134 §1). orphan_lease_ids
-- are the last 32 leases that were replaced by a renewal which did not name
-- them, as ",id,id,": nobody holds them, or another machine does. shared_since
-- is set when such leases were named twice within two minutes. lease_address is where the last renewal came
-- from, other_address where the machine whose lease it passed over was.
ALTER TABLE agents ADD COLUMN orphan_lease_ids TEXT NOT NULL DEFAULT '';
ALTER TABLE agents ADD COLUMN orphan_named_at TEXT;
-- When a renewal last named a passed-over lease, to tell of each one.
ALTER TABLE agents ADD COLUMN orphan_marked_at TEXT;
ALTER TABLE agents ADD COLUMN shared_since TEXT;
ALTER TABLE agents ADD COLUMN lease_address TEXT NOT NULL DEFAULT '';
ALTER TABLE agents ADD COLUMN other_address TEXT NOT NULL DEFAULT '';
-- Agents of the shared development token never have a host, so they are not
-- counted as unused identities (ADR-134 §5).
ALTER TABLE agents ADD COLUMN shared_enrollment BOOLEAN NOT NULL DEFAULT FALSE;
-- A renewal refused for the host's clock is remembered, so that the host can
-- say so (roadmap 161.7).
ALTER TABLE agents ADD COLUMN clock_off_seconds INTEGER NOT NULL DEFAULT 0;
ALTER TABLE agents ADD COLUMN clock_off_at TEXT;
