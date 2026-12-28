-- name: InsertSong :exec
INSERT INTO songs (id, title, created_at, updated_at)
VALUES (?, ?, ?, ?);

-- name: InsertTrack :exec
INSERT INTO tracks (
  id, album_variant_id, song_id, title, disc_number, track_number, duration_ms, created_at, updated_at
)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: UpdateTrackMetadata :exec
UPDATE tracks
SET title = ?, disc_number = ?, track_number = ?, duration_ms = ?, updated_at = ?
WHERE id = ?;

-- name: GetTrackByID :one
SELECT id, album_variant_id, song_id, title, disc_number, track_number, duration_ms, created_at, updated_at
FROM tracks
WHERE id = ?;
