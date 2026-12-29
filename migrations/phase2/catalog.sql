-- Dedicated schema. Normalize only the schema qualifier for cross-installation comparison.
-- $1 selects the independently installed G09 pair. Its worker ACL is checked
-- separately because the role name is deployment-specific.
WITH rel AS (
    SELECT * FROM pg_class WHERE relnamespace=current_schema()::regnamespace AND relkind IN ('r','v')
        AND (relname IN ('recovery_events','recovery_reviews'))=$1
), definitions AS (
    SELECT concat_ws('|','table',relname,relkind,relrowsecurity,relforcerowsecurity,reloptions,
        CASE WHEN relkind='v' THEN pg_get_viewdef(oid) END) AS def FROM rel
    UNION ALL SELECT concat_ws('|','column',relname,attname,attnum,format_type(atttypid,atttypmod),
        attnotnull,attgenerated,attidentity,pg_get_expr(adbin,adrelid))
        FROM rel r JOIN pg_attribute a ON r.oid=a.attrelid LEFT JOIN pg_attrdef d ON adrelid=r.oid AND adnum=attnum
        WHERE attnum>0 AND NOT attisdropped
    UNION ALL SELECT concat_ws('|','constraint',relname,conname,convalidated,pg_get_constraintdef(c.oid))
        FROM rel r JOIN pg_constraint c ON conrelid=r.oid
    UNION ALL SELECT concat_ws('|','index',indisvalid,indisready,indislive,pg_get_indexdef(indexrelid))
        FROM rel r JOIN pg_index ON indrelid=r.oid
    UNION ALL SELECT concat_ws('|','trigger',relname,tgenabled,pg_get_triggerdef(t.oid))
        FROM rel r JOIN pg_trigger t ON tgrelid=r.oid WHERE NOT tgisinternal
    UNION ALL SELECT concat_ws('|','policy',relname,polname,polroles,polcmd,polpermissive,
        pg_get_expr(polqual,polrelid),pg_get_expr(polwithcheck,polrelid))
        FROM rel r JOIN pg_policy ON polrelid=r.oid
    -- Include grants on new relations, columns and routines. Legacy runtime
    -- grants are installed independently and have their own permission checks.
    UNION ALL SELECT concat_ws('|','acl',relname,relacl) FROM rel
        WHERE NOT $1 AND relname NOT IN ('tasks','budget_accounts','gateway_requests','attempts','outbox','budget_postings')
    UNION ALL SELECT concat_ws('|','column_acl',relname,attname,attacl)
        FROM rel r JOIN pg_attribute a ON r.oid=a.attrelid WHERE NOT $1 AND attacl IS NOT NULL
        AND relname NOT IN ('tasks','budget_accounts','gateway_requests','attempts','outbox','budget_postings')
    UNION ALL SELECT concat_ws('|','execute',proname,proacl) FROM pg_proc
        WHERE NOT $1 AND pronamespace=current_schema()::regnamespace
          AND proname NOT IN ('post_attempt','guard_attempt_update','guard_request_status')
    UNION ALL SELECT concat_ws('|','function',proname,pg_get_functiondef(oid))
        FROM pg_proc WHERE NOT $1 AND pronamespace=current_schema()::regnamespace AND prokind='f'
)
SELECT encode(sha256(convert_to(string_agg(replace(replace(def,' '||current_schema()::text||'.',' <schema>.'),quote_literal(current_schema()),'<schema>'),
    E'\n' ORDER BY def COLLATE "C"),'UTF8')),'hex') FROM definitions;
