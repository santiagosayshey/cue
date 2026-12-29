-- name: DeleteTrackCreditsByTrackID :exec
DELETE FROM track_credits
WHERE track_id = ?;

-- name: InsertTrackCredit :exec
INSERT INTO track_credits (track_id, artist_id, role, position)
VALUES (?, ?, ?, ?);

-- name: ListTrackCreditsByTrackID :many
SELECT
  tc.track_id,
  tc.artist_id,
  a.name AS artist_name,
  tc.role,
  tc.position
FROM track_credits tc
JOIN artists a ON a.id = tc.artist_id
WHERE tc.track_id = ?
ORDER BY tc.position ASC, tc.artist_id ASC, tc.role ASC;

-- name: ListAllTrackCreditsWithArtists :many
SELECT
  av.album_id,
  tc.track_id,
  tc.artist_id,
  a.name AS artist_name,
  tc.role,
  tc.position
FROM track_credits tc
JOIN tracks t ON t.id = tc.track_id
JOIN album_variants av ON av.id = t.album_variant_id
JOIN artists a ON a.id = tc.artist_id
ORDER BY av.album_id ASC, t.disc_number ASC, t.track_number ASC, t.title COLLATE NOCASE ASC, t.id ASC, tc.position ASC, tc.artist_id ASC, tc.role ASC;

-- name: ListAlbumsForArtist :many
SELECT DISTINCT
  a.id,
  a.title,
  a.release_year,
  a.genres_json,
  a.created_at,
  a.updated_at
FROM albums a
JOIN album_variants av ON av.album_id = a.id
JOIN tracks t ON t.album_variant_id = av.id
JOIN track_credits tc ON tc.track_id = t.id
WHERE tc.artist_id = ?
  AND tc.role IN ('primary', 'featured', 'guest')
ORDER BY a.title COLLATE NOCASE ASC, a.id ASC;

-- name: ListAlbumTracksForArtist :many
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
WHERE av.album_id IN (
  SELECT DISTINCT av2.album_id
  FROM album_variants av2
  JOIN tracks t2 ON t2.album_variant_id = av2.id
  JOIN track_credits tc2 ON tc2.track_id = t2.id
  WHERE tc2.artist_id = ?
    AND tc2.role IN ('primary', 'featured', 'guest')
)
ORDER BY av.album_id ASC, t.disc_number ASC, t.track_number ASC, t.title COLLATE NOCASE ASC, t.id ASC;

-- name: ListTrackCreditsForArtistAlbums :many
SELECT
  av.album_id,
  tc.track_id,
  tc.artist_id,
  a.name AS artist_name,
  tc.role,
  tc.position
FROM track_credits tc
JOIN tracks t ON t.id = tc.track_id
JOIN album_variants av ON av.id = t.album_variant_id
JOIN artists a ON a.id = tc.artist_id
WHERE av.album_id IN (
  SELECT DISTINCT av2.album_id
  FROM album_variants av2
  JOIN tracks t2 ON t2.album_variant_id = av2.id
  JOIN track_credits tc2 ON tc2.track_id = t2.id
  WHERE tc2.artist_id = ?
    AND tc2.role IN ('primary', 'featured', 'guest')
)
ORDER BY av.album_id ASC, t.disc_number ASC, t.track_number ASC, t.title COLLATE NOCASE ASC, t.id ASC, tc.position ASC, tc.artist_id ASC, tc.role ASC;
