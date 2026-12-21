-- G09 private queues. Run once as the ledger schema owner after G05.
-- Set search_path to the trusted ledger schema, and pass the dedicated
-- worker role with psql -v worker_role=... . Never run as the gateway.
BEGIN;
SET LOCAL lock_timeout = '5s';

CREATE TABLE recovery_events (
    event_id uuid PRIMARY KEY REFERENCES outbox(event_id),
    payload jsonb NOT NULL CHECK (jsonb_typeof(payload) = 'object'
        AND payload ? 'event_id' AND payload->>'event_id' = event_id::text),
    received_at timestamptz NOT NULL DEFAULT clock_timestamp()
);

CREATE TABLE recovery_reviews (
    review_id bytea PRIMARY KEY CHECK (octet_length(review_id) = 32),
    payload jsonb NOT NULL CHECK (jsonb_typeof(payload) = 'object'
        AND payload ? 'reason' AND payload ? 'bill'),
    queued_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX recovery_reviews_order ON recovery_reviews (queued_at, review_id);

REVOKE ALL ON recovery_events, recovery_reviews FROM PUBLIC;
GRANT SELECT, INSERT (event_id, payload) ON recovery_events TO :"worker_role";
GRANT SELECT, INSERT (review_id, payload) ON recovery_reviews TO :"worker_role";
GRANT SELECT, UPDATE (published_at) ON outbox TO :"worker_role";
COMMIT;
