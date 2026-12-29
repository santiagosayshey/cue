-- name: UpsertAlbumVariantLayer :exec
INSERT INTO album_variant_layers (album_variant_id, source, payload, updated_at)
VALUES (?, ?, ?, ?)
ON CONFLICT(album_variant_id, source) DO UPDATE SET
  payload = excluded.payload,
  updated_at = excluded.updated_at;

-- name: DeleteAlbumVariantLayer :execrows
DELETE FROM album_variant_layers
WHERE album_variant_id = ? AND source = ?;

-- name: GetAlbumVariantLayer :one
SELECT album_variant_id, source, payload, updated_at
FROM album_variant_layers
WHERE album_variant_id = ? AND source = ?;

-- name: ListAlbumVariantLayersByVariantID :many
SELECT album_variant_id, source, payload, updated_at
FROM album_variant_layers
WHERE album_variant_id = ?
ORDER BY source ASC;

-- name: ListAllAlbumVariantLayers :many
SELECT album_variant_id, source, payload, updated_at
FROM album_variant_layers
ORDER BY album_variant_id ASC, source ASC;
