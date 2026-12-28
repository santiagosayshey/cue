-- name: UpsertLibrary :exec
INSERT INTO libraries (id, root_path, created_at, updated_at)
VALUES (?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET
  root_path = excluded.root_path,
  updated_at = excluded.updated_at;

-- name: ListLibraries :many
SELECT id, root_path, created_at, updated_at
FROM libraries
ORDER BY id ASC;
