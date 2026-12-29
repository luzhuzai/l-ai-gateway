-- The four read-only checks from contracts/reconcile.sql, under the migration write barrier.
DO $$
BEGIN
    IF EXISTS (-- 1. 每层账户余额分别与分录净额、权威尝试状态核对。三个层级不能相加。
WITH posted AS (
  SELECT account_id, sum(held_delta_nanos) AS held, sum(spent_delta_nanos) AS spent
  FROM budget_postings GROUP BY account_id
), expected AS (
  SELECT b.account_id,
    sum(CASE WHEN a.billing_status IN ('HELD','PENDING')
             THEN a.reserved_nanos ELSE 0 END) AS held,
    sum(CASE WHEN a.billing_status = 'SETTLED'
             THEN a.charged_nanos ELSE 0 END) AS spent
  FROM attempts a JOIN gateway_requests r USING (request_id)
  JOIN budget_accounts b ON b.tenant_id = r.tenant_id
     AND (b.project_id IS NULL OR b.project_id = r.project_id)
     AND (b.task_id IS NULL OR b.task_id = r.task_id)
  GROUP BY b.account_id
)
SELECT b.account_id, b.held_nanos, b.spent_nanos,
       coalesce(p.held,0) AS posted_held, coalesce(p.spent,0) AS posted_spent,
       coalesce(e.held,0) AS expected_held, coalesce(e.spent,0) AS expected_spent
FROM budget_accounts b LEFT JOIN posted p USING (account_id)
LEFT JOIN expected e USING (account_id)
WHERE b.held_nanos <> coalesce(p.held,0) OR b.spent_nanos <> coalesce(p.spent,0)
   OR b.held_nanos <> coalesce(e.held,0) OR b.spent_nanos <> coalesce(e.spent,0)
    ) THEN RAISE EXCEPTION 'ledger reconciliation group 1' USING ERRCODE='23514'; END IF;
    IF EXISTS (

-- 2. 每个尝试必须能找到两层或三层账户，防止上一个查询漏掉缺失的账户。
SELECT a.attempt_id, count(b.account_id) AS actual_accounts,
       CASE WHEN r.task_id IS NULL THEN 2 ELSE 3 END AS required_accounts
FROM attempts a JOIN gateway_requests r USING (request_id)
LEFT JOIN budget_accounts b ON b.tenant_id = r.tenant_id
 AND (b.project_id IS NULL OR b.project_id = r.project_id)
 AND (b.task_id IS NULL OR b.task_id = r.task_id)
GROUP BY a.attempt_id, r.task_id
HAVING count(b.account_id) <> CASE WHEN r.task_id IS NULL THEN 2 ELSE 3 END
    ) THEN RAISE EXCEPTION 'ledger reconciliation group 2' USING ERRCODE='23514'; END IF;
    IF EXISTS (

-- 3. 预占成功进入 attempts 就计一次。PENDING 仅冻结额度，不再占活跃并发。
SELECT t.task_id, t.steps_used, t.attempts_used, t.current_parallel,
       count(DISTINCT r.step_id) FILTER (WHERE a.attempt_id IS NOT NULL) AS expected_steps,
       count(a.attempt_id) AS expected_attempts,
       count(*) FILTER (WHERE a.billing_status='HELD') AS expected_parallel
FROM tasks t LEFT JOIN gateway_requests r ON r.task_id=t.task_id AND r.api_operation='chat.completions'
LEFT JOIN attempts a ON a.request_id=r.request_id
GROUP BY t.task_id
HAVING t.steps_used <> count(DISTINCT r.step_id) FILTER (WHERE a.attempt_id IS NOT NULL)
    OR t.attempts_used <> count(a.attempt_id)
    OR t.current_parallel <> count(*) FILTER (WHERE a.billing_status='HELD')
    ) THEN RAISE EXCEPTION 'ledger reconciliation group 3' USING ERRCODE='23514'; END IF;
    IF EXISTS (

-- 4. 不允许账务事件把不同的请求、尝试或账户拼接在一起。
SELECT o.event_id, o.request_id, o.attempt_id, p.account_id
FROM outbox o JOIN budget_postings p USING (event_id)
JOIN budget_accounts b USING (account_id)
JOIN gateway_requests r ON r.request_id=o.request_id
LEFT JOIN attempts a ON a.attempt_id=o.attempt_id
WHERE a.request_id IS DISTINCT FROM r.request_id OR b.tenant_id <> r.tenant_id
   OR (b.project_id IS NOT NULL AND b.project_id <> r.project_id)
   OR (b.task_id IS NOT NULL AND b.task_id IS DISTINCT FROM r.task_id)
    ) THEN RAISE EXCEPTION 'ledger reconciliation group 4' USING ERRCODE='23514'; END IF;
    -- A join via postings alone misses orphan or mispaired events.
    IF EXISTS (
        SELECT FROM outbox o JOIN gateway_requests r USING(request_id)
        LEFT JOIN attempts a ON a.attempt_id=o.attempt_id AND a.request_id=o.request_id
        WHERE (o.attempt_id IS NOT NULL AND a.request_id IS NULL)
           OR (r.api_operation='chat.completions' AND o.attempt_id IS NULL)
           OR (o.attempt_id IS NOT NULL AND NOT EXISTS(SELECT FROM budget_postings b WHERE b.event_id=o.event_id))
    ) OR EXISTS (
        SELECT FROM attempts a LEFT JOIN outbox o ON a.ledger_event_id=o.event_id
        AND a.attempt_id=o.attempt_id AND a.request_id=o.request_id WHERE o.event_id IS NULL
    ) THEN RAISE EXCEPTION 'invalid v1 event scope' USING ERRCODE='23514',CONSTRAINT='event_scope'; END IF;
END $$;
