-- name: UpsertAlbumLayer :exec
INSERT INTO album_layers (album_id, source, payload, updated_at)
VALUES (?, ?, ?, ?)
ON CONFLICT(album_id, source) DO UPDATE SET
  payload = excluded.payload,
  updated_at = excluded.updated_at;

-- name: DeleteAlbumLayer :execrows
DELETE FROM album_layers
WHERE album_id = ? AND source = ?;

-- name: GetAlbumLayer :one
SELECT album_id, source, payload, updated_at
FROM album_layers
WHERE album_id = ? AND source = ?;

-- name: ListAlbumLayersByAlbumID :many
SELECT album_id, source, payload, updated_at
FROM album_layers
WHERE album_id = ?
ORDER BY source ASC;

-- name: ListAllAlbumLayers :many
SELECT album_id, source, payload, updated_at
FROM album_layers
ORDER BY album_id ASC, source ASC;
