-- The last sign-in with a password of each account, and the tries that failed
-- since then: told at the next sign-in. Ended sessions are deleted after some
-- days, so it is kept apart, one row per account. client is in fixed words
-- (domain.ClientName), never the header. Times are Unix nanoseconds.
CREATE TABLE last_sign_ins (
    user_id INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    signed_in_at_ns INTEGER NOT NULL,
    client TEXT NOT NULL,
    client_ip TEXT NOT NULL,
    failed_tries INTEGER NOT NULL DEFAULT 0
);
