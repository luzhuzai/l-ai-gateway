-- A rerun compares the frozen source, never reclassifies a commercial request.
-- A separate explicitly requested write barrier adds old-binary deltas.
DO $$
DECLARE first_batch bigint; batch_no bigint;
BEGIN
    IF current_setting('lai.capture')='on' THEN
        SELECT coalesce(max(batch),0)+1 INTO first_batch FROM legacy_manifest;
        INSERT INTO legacy_manifest
        SELECT tenant_id,project_id,principal_id,request_id,sha256(key_hmac||body_hmac),
               first_batch+(row_number() OVER(ORDER BY request_id)-1)/1000
        FROM gateway_requests g WHERE NOT EXISTS(SELECT FROM request_origins o WHERE o.request_id=g.request_id)
          AND NOT EXISTS(SELECT FROM legacy_manifest l WHERE l.request_id=g.request_id);
        FOR batch_no IN SELECT DISTINCT batch FROM legacy_manifest WHERE batch>=first_batch ORDER BY batch LOOP
            INSERT INTO request_origins SELECT tenant_id,project_id,principal_id,request_id,'legacy_internal'
                FROM legacy_manifest WHERE batch=batch_no;
        END LOOP;
    END IF;
    IF EXISTS (
        SELECT FROM legacy_manifest l LEFT JOIN request_origins o USING(tenant_id,project_id,principal_id,request_id)
        LEFT JOIN gateway_requests g USING(tenant_id,project_id,principal_id,request_id)
        WHERE o.origin IS DISTINCT FROM 'legacy_internal' OR l.digest IS DISTINCT FROM sha256(g.key_hmac||g.body_hmac)
    ) OR EXISTS (
        SELECT FROM request_origins o LEFT JOIN legacy_manifest l USING(request_id)
        LEFT JOIN request_admissions a USING(request_id)
        WHERE (o.origin='legacy_internal')<>(l.request_id IS NOT NULL)
           OR (o.origin='retail')<>(a.request_id IS NOT NULL)
    ) THEN RAISE EXCEPTION 'source conflict' USING ERRCODE='23514',CONSTRAINT='legacy_origin_mismatch'; END IF;
    IF EXISTS(SELECT FROM gateway_requests g LEFT JOIN request_origins o USING(request_id) WHERE o.request_id IS NULL)
    THEN RAISE EXCEPTION 'unclassified request' USING ERRCODE='23514',CONSTRAINT='capture_required'; END IF;
END $$;
