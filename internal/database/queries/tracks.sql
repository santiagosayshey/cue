-- name: InsertSong :exec
INSERT INTO songs (id, title, created_at, updated_at)
VALUES (?, ?, ?, ?);

-- name: GetSongByID :one
SELECT id, title, created_at, updated_at
FROM songs
WHERE id = ?;

-- name: ListSongs :many
SELECT id, title, created_at, updated_at
FROM songs
ORDER BY id ASC;

-- name: UpdateSongMaterialized :exec
UPDATE songs
SET title = ?, updated_at = ?
WHERE id = ?;

-- name: InsertTrack :exec
INSERT INTO tracks (
  id, album_variant_id, song_id, title, disc_number, track_number, duration_ms, genres_json, created_at, updated_at
)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: UpdateTrackMaterialized :exec
UPDATE tracks
SET title = ?, disc_number = ?, track_number = ?, genres_json = ?, updated_at = ?
WHERE id = ?;

-- name: UpdateTrackDuration :exec
UPDATE tracks
SET duration_ms = ?, updated_at = ?
WHERE id = ?;

-- name: GetTrackByID :one
SELECT id, album_variant_id, song_id, title, disc_number, track_number, duration_ms, genres_json, created_at, updated_at
FROM tracks
WHERE id = ?;

-- name: ListTracks :many
SELECT id, album_variant_id, song_id, title, disc_number, track_number, duration_ms, genres_json, created_at, updated_at
FROM tracks
ORDER BY id ASC;

-- name: CountTracksByAlbumID :one
SELECT COUNT(*)
FROM tracks t
JOIN album_variants av ON av.id = t.album_variant_id
WHERE av.album_id = ?;

-- name: CountTracksByVariantID :one
SELECT COUNT(*)
FROM tracks
WHERE album_variant_id = ?;
