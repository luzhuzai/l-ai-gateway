-- Run once as the owner after 001, with the same owner-controlled search_path.
-- No backfill. Existing settlement evidence and postings remain untouched.
BEGIN;
SET LOCAL lock_timeout = '5s';

CREATE FUNCTION guard_attempt_update() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF OLD.status <> NEW.status AND NOT (
        (OLD.status = 'RESERVED' AND NEW.status IN ('SENDING','FAILED','CANCELLED')) OR
        (OLD.status = 'SENDING' AND NEW.status = 'STREAMING') OR
        (OLD.status IN ('SENDING','STREAMING') AND NEW.status IN ('SUCCEEDED','FAILED','CANCELLED','UNKNOWN'))
    ) THEN
        RAISE EXCEPTION 'invalid attempt transition' USING ERRCODE = '23514';
    END IF;
    IF (OLD.provider_request_id IS NOT NULL AND NEW.provider_request_id IS DISTINCT FROM OLD.provider_request_id)
        OR (OLD.bill_line IS NOT NULL AND NEW.bill_line IS DISTINCT FROM OLD.bill_line) THEN
        RAISE EXCEPTION 'immutable supplier identity' USING ERRCODE = '23514';
    END IF;
    -- A rolling upgrade may still have writers sending unversioned VerifiedBill (3).
    IF NEW.billing_status = 'SETTLED' AND NEW.finish_meta->>'proof' = '3'
        AND NEW.bill_revision IS NULL AND OLD.billing_status <> 'SETTLED' THEN
        RAISE EXCEPTION 'unversioned bill' USING ERRCODE = '23514';
    END IF;
    IF OLD.billing_status = 'SETTLED' AND OLD.finish_meta->>'proof' = '3' AND OLD.bill_revision IS NULL
        AND (NEW.bill_revision IS NOT NULL OR NEW.finish_meta->>'proof' IS DISTINCT FROM '3') THEN
        RAISE EXCEPTION 'unversioned settlement requires manual reconciliation' USING ERRCODE = '23514';
    END IF;
    RETURN NEW;
END;
$$;

CREATE FUNCTION guard_request_status() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF OLD.status <> NEW.status AND NOT (
        (OLD.status = 'ACCEPTED' AND NEW.status IN ('RUNNING','SUCCEEDED','FAILED','CANCELLED')) OR
        (OLD.status = 'RUNNING' AND NEW.status IN ('SUCCEEDED','FAILED','CANCELLED','UNKNOWN'))
    ) THEN
        RAISE EXCEPTION 'invalid request transition' USING ERRCODE = '23514';
    END IF;
    RETURN NEW;
END;
$$;

CREATE TRIGGER guard_request_status BEFORE UPDATE OF status ON gateway_requests
    FOR EACH ROW EXECUTE FUNCTION guard_request_status();
CREATE TRIGGER guard_attempt_update BEFORE UPDATE ON attempts
    FOR EACH ROW EXECUTE FUNCTION guard_attempt_update();
COMMIT;
