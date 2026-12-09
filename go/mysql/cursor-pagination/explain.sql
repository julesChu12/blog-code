-- 覆盖索引与回表。
EXPLAIN SELECT id FROM crm_leads WHERE owner_id = 10086 AND status = 2;
EXPLAIN SELECT id, customer_name FROM crm_leads WHERE owner_id = 10086 AND status = 2;

-- 等值与 IN 对联合索引排序的影响。
EXPLAIN ANALYZE SELECT id FROM crm_leads WHERE owner_id = 10086 AND status = 2
ORDER BY updated_at DESC, id DESC LIMIT 20;
EXPLAIN ANALYZE SELECT id FROM crm_leads WHERE owner_id = 10086 AND status IN (1, 2)
ORDER BY updated_at DESC, id DESC LIMIT 20;

-- 对比深分页与使用相同边界的游标分页。
SELECT updated_at, id INTO @cursor_at, @cursor_id
FROM crm_leads WHERE owner_id = 10086 AND status = 2
ORDER BY updated_at DESC, id DESC LIMIT 199, 1;

EXPLAIN ANALYZE
SELECT id, customer_name FROM crm_leads WHERE owner_id = 10086 AND status = 2
ORDER BY updated_at DESC, id DESC LIMIT 200, 20;

EXPLAIN ANALYZE
SELECT id, customer_name FROM crm_leads WHERE owner_id = 10086 AND status = 2
  AND (updated_at < @cursor_at OR (updated_at = @cursor_at AND id < @cursor_id))
ORDER BY updated_at DESC, id DESC LIMIT 20;
