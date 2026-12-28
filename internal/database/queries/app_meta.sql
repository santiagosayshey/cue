-- name: GetAppMeta :one
SELECT key, value
FROM app_meta
WHERE key = ?;

-- name: UpsertAppMeta :exec
INSERT INTO app_meta (key, value)
VALUES (?, ?)
ON CONFLICT(key) DO UPDATE SET
  value = excluded.value;
