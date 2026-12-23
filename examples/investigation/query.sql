SELECT COUNT(*) AS rejected
FROM requests
WHERE recorded_at >= '2026-04-01T00:00:00Z'
  AND recorded_at < '2026-04-02T00:00:00Z'
  AND status = 429
