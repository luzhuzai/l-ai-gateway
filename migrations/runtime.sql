-- After 001, as owner with the ledger schema first on search_path.
-- psql -v ledger_role=... -f migrations/runtime.sql
-- Grant USAGE on the schema separately. The role must not inherit ownership.
GRANT SELECT ON tasks, gateway_requests, attempts TO :"ledger_role";
GRANT UPDATE (steps_used, attempts_used, current_parallel) ON tasks TO :"ledger_role";
GRANT INSERT, UPDATE (status) ON gateway_requests TO :"ledger_role";
GRANT INSERT, UPDATE (status, billing_status, charged_nanos, updated_at,
    provider_request_id, usage_counts, ledger_event_id, finish_meta, bill_line, bill_revision)
    ON attempts TO :"ledger_role";
