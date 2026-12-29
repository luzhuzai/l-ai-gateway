-- Resolve the dedicated G09 worker by the owner grant, never by a role-name
-- convention. Check the exact grants from runtime.sql (minus both INSERTs)
-- and queues.sql. Other v1 applications can have their own legacy grants.
WITH relations AS (
    SELECT oid,relname,relowner,relacl FROM pg_class
    WHERE relnamespace=current_schema()::regnamespace AND relkind='r'
), grants AS (
    SELECT relname,'' AS col,a.* FROM relations r,aclexplode(r.relacl) a
    WHERE a.grantee<>r.relowner
    UNION ALL
    SELECT relname,c.attname,a.* FROM relations r JOIN pg_attribute c ON c.attrelid=r.oid,
        aclexplode(c.attacl) a WHERE a.grantee<>r.relowner
), expected(relname,col,privilege_type) AS (
    VALUES ('recovery_events','','SELECT'),('recovery_reviews','','SELECT'),
        ('recovery_events','event_id','INSERT'),('recovery_events','payload','INSERT'),
        ('recovery_reviews','review_id','INSERT'),('recovery_reviews','payload','INSERT'),
        ('outbox','','SELECT'),('outbox','published_at','UPDATE'),
        ('tasks','','SELECT'),('tasks','steps_used','UPDATE'),('tasks','attempts_used','UPDATE'),
        ('tasks','current_parallel','UPDATE'),('gateway_requests','','SELECT'),
        ('gateway_requests','status','UPDATE'),('attempts','','SELECT')
    UNION ALL SELECT 'attempts',c,'UPDATE' FROM unnest(ARRAY['status','billing_status','charged_nanos',
        'updated_at','provider_request_id','usage_counts','ledger_event_id','finish_meta','bill_line','bill_revision']) c
)
SELECT r.rolname FROM pg_roles r
JOIN grants g ON g.grantee=r.oid AND g.relname='recovery_events' AND g.col='' AND g.privilege_type='SELECT'
WHERE NOT (r.rolsuper OR r.rolbypassrls OR r.rolcreaterole OR r.rolcreatedb OR r.rolreplication)
    AND NOT EXISTS(SELECT FROM pg_auth_members WHERE member=r.oid)
    AND has_schema_privilege(r.oid,current_schema(),'USAGE')
    AND NOT EXISTS (SELECT FROM relations WHERE relname IN ('recovery_events','recovery_reviews')
        AND NOT (relacl @> acldefault('r',relowner)))
    AND NOT EXISTS (
        SELECT FROM expected e FULL JOIN (
            SELECT * FROM grants WHERE grantee IN (0,r.oid) OR relname IN ('recovery_events','recovery_reviews')
        ) a USING(relname,col,privilege_type)
        WHERE e.relname IS NULL OR a.relname IS NULL OR a.grantee<>r.oid
           OR a.grantor<>current_user::regrole OR a.is_grantable
    );
