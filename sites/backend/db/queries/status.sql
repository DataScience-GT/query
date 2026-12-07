-- name: UpsertStatusSample :exec
-- A retry may repeat a write that already committed, so the row is replaced.
INSERT INTO status_sample (bucket_start, instance_id, requests, errors, p50_ms, p95_ms, p99_ms, db_ok, db_ms)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
ON CONFLICT (bucket_start, instance_id) DO UPDATE SET
	requests = excluded.requests,
	errors = excluded.errors,
	p50_ms = excluded.p50_ms,
	p95_ms = excluded.p95_ms,
	p99_ms = excluded.p99_ms,
	db_ok = excluded.db_ok,
	db_ms = excluded.db_ms;

-- name: PruneStatusSamples :exec
DELETE FROM status_sample WHERE bucket_start < $1;

-- name: StatusBuckets :many
-- Instances are summed per bucket first, because the uptime rule applies to the
-- bucket, not to one instance. The slowest instance's p95 stands in for the
-- bucket's: an average of percentiles is not a percentile.
SELECT
	bucket_start,
	sum(requests)::int AS requests,
	sum(errors)::int AS errors,
	max(p95_ms)::int AS p95_ms,
	coalesce(max(p99_ms), 0)::int AS p99_ms,
	(count(p99_ms) > 0)::bool AS has_p99,
	bool_and(db_ok)::bool AS db_ok,
	max(db_ms)::int AS db_ms
FROM status_sample
WHERE bucket_start >= $1
GROUP BY bucket_start
ORDER BY bucket_start;

-- name: StatusDays :many
-- The finished UTC days in [since, until), from the same per-bucket sums.
SELECT
	to_char(date_trunc('day', bucket_start AT TIME ZONE 'UTC'), 'YYYY-MM-DD')::text AS day,
	sum(requests)::int AS requests,
	sum(errors)::int AS errors,
	max(p95_ms)::int AS worst_p95_ms,
	coalesce(max(p99_ms), 0)::int AS worst_p99_ms,
	(count(p99_ms) > 0)::bool AS has_p99,
	count(*)::int AS buckets,
	(count(*) FILTER (WHERE NOT db_ok))::int AS buckets_db_down,
	(count(*) FILTER (WHERE db_ok AND (requests = 0 OR errors::float8 / requests < sqlc.arg(error_rate_limit)::float8)))::int AS buckets_up
FROM (
	SELECT
		bucket_start,
		sum(requests)::int AS requests,
		sum(errors)::int AS errors,
		max(p95_ms)::int AS p95_ms,
		max(p99_ms) AS p99_ms,
		bool_and(db_ok) AS db_ok
	FROM status_sample
	WHERE bucket_start >= sqlc.arg(since) AND bucket_start < sqlc.arg(until)
	GROUP BY bucket_start
) b
GROUP BY 1
ORDER BY 1;
