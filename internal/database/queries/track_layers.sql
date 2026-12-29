-- name: UpsertTrackLayer :exec
INSERT INTO track_layers (track_id, source, payload, updated_at)
VALUES (?, ?, ?, ?)
ON CONFLICT(track_id, source) DO UPDATE SET
  payload = excluded.payload,
  updated_at = excluded.updated_at;

-- name: DeleteTrackLayer :execrows
DELETE FROM track_layers
WHERE track_id = ? AND source = ?;

-- name: ListTrackFileLayersByAlbumID :many
SELECT tl.track_id, tl.payload
FROM track_layers tl
JOIN tracks t ON t.id = tl.track_id
JOIN album_variants av ON av.id = t.album_variant_id
WHERE av.album_id = ? AND tl.source = 'file'
ORDER BY t.disc_number ASC, t.track_number ASC, t.id ASC;

-- name: ListTrackLayersByTrackID :many
SELECT track_id, source, payload, updated_at
FROM track_layers
WHERE track_id = ?
ORDER BY source ASC;

-- name: ListAllTrackLayers :many
SELECT track_id, source, payload, updated_at
FROM track_layers
ORDER BY track_id ASC, source ASC;
