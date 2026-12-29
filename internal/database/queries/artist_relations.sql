-- name: UpsertArtistRelation :exec
INSERT INTO artist_relations (source_artist_id, target_artist_id, relation, created_at)
VALUES (?, ?, ?, ?)
ON CONFLICT (source_artist_id, target_artist_id, relation) DO NOTHING;

-- name: DeleteArtistRelation :execrows
DELETE FROM artist_relations
WHERE source_artist_id = ?
  AND target_artist_id = ?
  AND relation = ?;

-- name: ListArtistRelations :many
SELECT
  a.id AS artist_id,
  a.name AS artist_name,
  a.kind AS artist_kind,
  ar.relation,
  CAST('outgoing' AS TEXT) AS direction
FROM artist_relations ar
JOIN artists a ON a.id = ar.target_artist_id
WHERE ar.source_artist_id = sqlc.arg(artist_id)
UNION ALL
SELECT
  a.id AS artist_id,
  a.name AS artist_name,
  a.kind AS artist_kind,
  ar.relation,
  CAST('incoming' AS TEXT) AS direction
FROM artist_relations ar
JOIN artists a ON a.id = ar.source_artist_id
WHERE ar.target_artist_id = sqlc.arg(artist_id)
ORDER BY direction DESC, relation ASC, artist_name COLLATE NOCASE ASC, artist_id ASC;
