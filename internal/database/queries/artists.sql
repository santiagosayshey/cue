-- name: InsertArtist :exec
INSERT INTO artists (id, name, normalized_name, sort_name, kind, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?);

-- name: GetArtistByID :one
SELECT id, name, normalized_name, sort_name, kind, created_at, updated_at
FROM artists
WHERE id = ?;

-- name: FindFirstArtistByNormalizedName :one
SELECT id, name, normalized_name, sort_name, kind, created_at, updated_at
FROM artists
WHERE normalized_name = ?
ORDER BY id ASC
LIMIT 1;

-- name: ListArtists :many
SELECT id, name, normalized_name, sort_name, kind, created_at, updated_at
FROM artists
ORDER BY sort_name COLLATE NOCASE ASC, name COLLATE NOCASE ASC, id ASC;

-- name: UpdateArtistKind :exec
UPDATE artists
SET kind = ?, updated_at = ?
WHERE id = ?;
