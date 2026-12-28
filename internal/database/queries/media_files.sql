-- name: GetMediaFileByLibraryAndPath :one
SELECT
  id, library_id, track_id, rel_path, size_bytes, mtime_ns,
  format, bitrate, sample_rate, bit_depth, channels, created_at, updated_at
FROM media_files
WHERE library_id = ? AND rel_path = ?;

-- name: ListLibraryFileStates :many
SELECT rel_path, size_bytes, mtime_ns
FROM media_files
WHERE library_id = ?;

-- name: InsertMediaFile :exec
INSERT INTO media_files (
  id, library_id, track_id, rel_path, size_bytes, mtime_ns,
  format, bitrate, sample_rate, bit_depth, channels, created_at, updated_at
)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: UpdateMediaFile :exec
UPDATE media_files
SET
  track_id = ?,
  size_bytes = ?,
  mtime_ns = ?,
  format = ?,
  bitrate = ?,
  sample_rate = ?,
  bit_depth = ?,
  channels = ?,
  updated_at = ?
WHERE id = ?;

-- name: GetStreamSourceByTrackID :one
SELECT
  mf.id AS media_file_id,
  mf.rel_path,
  mf.format,
  l.root_path
FROM media_files mf
JOIN libraries l ON l.id = mf.library_id
WHERE mf.track_id = ?
ORDER BY mf.id ASC
LIMIT 1;
