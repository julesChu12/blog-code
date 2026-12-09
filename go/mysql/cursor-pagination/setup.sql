CREATE TABLE crm_leads (
    id BIGINT UNSIGNED PRIMARY KEY,
    owner_id BIGINT NOT NULL,
    status TINYINT NOT NULL,
    customer_name VARCHAR(64) NOT NULL,
    phone VARCHAR(20) NOT NULL,
    updated_at DATETIME(6) NOT NULL,
    KEY idx_owner_status_updated (owner_id, status, updated_at, id),
    KEY idx_phone (phone)
) ENGINE=InnoDB;

-- 合成 10,000 行，每 50 行共用一个时间戳，验证游标用主键处理并列时间。
INSERT INTO crm_leads (id, owner_id, status, customer_name, phone, updated_at)
WITH digits AS (
    SELECT 0 AS n UNION ALL SELECT 1 UNION ALL SELECT 2 UNION ALL SELECT 3
    UNION ALL SELECT 4 UNION ALL SELECT 5 UNION ALL SELECT 6
    UNION ALL SELECT 7 UNION ALL SELECT 8 UNION ALL SELECT 9
), numbers AS (
    SELECT 1 + a.n + 10 * b.n + 100 * c.n + 1000 * d.n AS n
    FROM digits AS a CROSS JOIN digits AS b CROSS JOIN digits AS c CROSS JOIN digits AS d
)
SELECT n, 10086 + MOD(n, 5), MOD(n, 4), CONCAT('示例 ', n),
       CONCAT('138', LPAD(n, 8, '0')),
       TIMESTAMPADD(SECOND, n DIV 50, '2026-01-01 00:00:00.123456')
FROM numbers;
