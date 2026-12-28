-- name: UpsertTrackLayer :exec
INSERT INTO track_layers (track_id, source, payload, updated_at)
VALUES (?, ?, ?, ?)
ON CONFLICT(track_id, source) DO UPDATE SET
  payload = excluded.payload,
  updated_at = excluded.updated_at;

-- name: DeleteTrackLayer :exec
DELETE FROM track_layers
WHERE track_id = ? AND source = ?;

-- name: ListTrackLayersByTrackID :many
SELECT track_id, source, payload, updated_at
FROM track_layers
WHERE track_id = ?
ORDER BY source ASC;

-- name: ListAllTrackLayers :many
SELECT track_id, source, payload, updated_at
FROM track_layers
ORDER BY track_id ASC, source ASC;
