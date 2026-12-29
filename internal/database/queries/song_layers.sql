-- name: UpsertSongLayer :exec
INSERT INTO song_layers (song_id, source, payload, updated_at)
VALUES (?, ?, ?, ?)
ON CONFLICT(song_id, source) DO UPDATE SET
  payload = excluded.payload,
  updated_at = excluded.updated_at;

-- name: DeleteSongLayer :execrows
DELETE FROM song_layers
WHERE song_id = ? AND source = ?;

-- name: ListSongLayersBySongID :many
SELECT song_id, source, payload, updated_at
FROM song_layers
WHERE song_id = ?
ORDER BY source ASC;

-- name: ListAllSongLayers :many
SELECT song_id, source, payload, updated_at
FROM song_layers
ORDER BY song_id ASC, source ASC;
