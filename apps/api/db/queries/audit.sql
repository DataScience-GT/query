-- name: InsertAuditLog :exec
INSERT INTO audit_logs (user_id, action, resource_id, severity, metadata)
VALUES ($1, $2, $3, $4, $5);

-- name: PruneRoutineAuditLogs :exec
-- Bound on created_at, which audit_created_at_idx covers.
DELETE FROM audit_logs WHERE created_at < $1 AND severity <> 'critical';

-- name: PruneAllAuditLogs :exec
DELETE FROM audit_logs WHERE created_at < $1;
