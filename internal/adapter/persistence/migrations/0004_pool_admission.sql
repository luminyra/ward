-- Apps that share a pool have one admission policy. Where they had several, the
-- strictest is that of all: nobody joins a restricted app through an open one.
UPDATE apps SET admission = pool.admission
FROM (
    SELECT pool_id, CASE WHEN bool_or(admission = 'closed') THEN 'closed' ELSE 'invite_only' END AS admission
    FROM apps GROUP BY pool_id HAVING count(DISTINCT admission) > 1
) pool
WHERE apps.pool_id = pool.pool_id AND apps.admission <> pool.admission;
