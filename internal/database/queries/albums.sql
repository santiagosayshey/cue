-- name: InsertAlbum :exec
INSERT INTO albums (id, title, release_year, genres_json, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?);

-- name: GetAlbumByID :one
SELECT id, title, release_year, genres_json, created_at, updated_at
FROM albums
WHERE id = ?;

-- name: UpdateAlbumMaterialized :exec
UPDATE albums
SET title = ?, release_year = ?, genres_json = ?, updated_at = ?
WHERE id = ?;

-- name: InsertAlbumVariant :exec
INSERT INTO album_variants (id, album_id, title, edition, release_year, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?);

-- name: GetAlbumVariantByID :one
SELECT id, album_id, title, edition, release_year, created_at, updated_at
FROM album_variants
WHERE id = ?;

-- name: ListAlbumVariants :many
SELECT id, album_id, title, edition, release_year, created_at, updated_at
FROM album_variants
ORDER BY id ASC;

-- name: UpdateAlbumVariantMaterialized :exec
UPDATE album_variants
SET title = ?, edition = ?, release_year = ?, updated_at = ?
WHERE id = ?;

-- name: FindAlbumVariantByDirAndTitle :one
SELECT av.id, av.album_id
FROM media_files mf
JOIN tracks t ON t.id = mf.track_id
JOIN album_variants av ON av.id = t.album_variant_id
LEFT JOIN album_variant_layers avl ON avl.album_variant_id = av.id AND avl.source = 'file'
WHERE mf.library_id = sqlc.arg(library_id)
  AND (av.title = sqlc.arg(album_title) OR CAST(json_extract(avl.payload, '$.title') AS TEXT) = sqlc.arg(album_title))
  AND substr(mf.rel_path, 1, length(CAST(sqlc.arg(dir_prefix) AS TEXT))) = CAST(sqlc.arg(dir_prefix) AS TEXT)
  AND instr(substr(mf.rel_path, length(CAST(sqlc.arg(dir_prefix) AS TEXT)) + 1), '/') = 0
LIMIT 1;

-- name: ListAlbums :many
SELECT id, title, release_year, genres_json, created_at, updated_at
FROM albums
ORDER BY title COLLATE NOCASE ASC, id ASC;

-- name: ListAlbumTracks :many
SELECT
  av.album_id,
  t.id,
  t.title,
  t.disc_number,
  t.track_number,
  t.duration_ms,
  t.genres_json
FROM tracks t
JOIN album_variants av ON av.id = t.album_variant_id
ORDER BY av.album_id ASC, t.disc_number ASC, t.track_number ASC, t.title COLLATE NOCASE ASC, t.id ASC;
