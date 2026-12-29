CREATE TABLE app_meta (
  key TEXT PRIMARY KEY,
  value TEXT NOT NULL
) STRICT;

CREATE TABLE libraries (
  id TEXT PRIMARY KEY CHECK (length(trim(id)) > 0),
  root_path TEXT NOT NULL CHECK (length(trim(root_path)) > 0),
  created_at TEXT NOT NULL CHECK (created_at GLOB '????-??-??T??:??:??.???Z'),
  updated_at TEXT NOT NULL CHECK (updated_at GLOB '????-??-??T??:??:??.???Z')
) STRICT;

CREATE TABLE albums (
  id TEXT PRIMARY KEY CHECK (id GLOB 'alb_*' AND length(id) = 30),
  title TEXT NOT NULL CHECK (length(trim(title)) > 0),
  created_at TEXT NOT NULL CHECK (created_at GLOB '????-??-??T??:??:??.???Z'),
  updated_at TEXT NOT NULL CHECK (updated_at GLOB '????-??-??T??:??:??.???Z'),
  release_year INTEGER CHECK (release_year IS NULL OR release_year > 0),
  genres_json TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(genres_json))
) STRICT;

CREATE TABLE album_variants (
  id TEXT PRIMARY KEY CHECK (id GLOB 'var_*' AND length(id) = 30),
  album_id TEXT NOT NULL REFERENCES albums(id) ON DELETE CASCADE,
  title TEXT NOT NULL CHECK (length(trim(title)) > 0),
  created_at TEXT NOT NULL CHECK (created_at GLOB '????-??-??T??:??:??.???Z'),
  updated_at TEXT NOT NULL CHECK (updated_at GLOB '????-??-??T??:??:??.???Z'),
  edition TEXT CHECK (edition IS NULL OR length(trim(edition)) > 0),
  release_year INTEGER CHECK (release_year IS NULL OR release_year > 0)
) STRICT;

CREATE INDEX idx_album_variants_album_id ON album_variants (album_id);

CREATE TABLE songs (
  id TEXT PRIMARY KEY CHECK (id GLOB 'sng_*' AND length(id) = 30),
  title TEXT NOT NULL CHECK (length(trim(title)) > 0),
  created_at TEXT NOT NULL CHECK (created_at GLOB '????-??-??T??:??:??.???Z'),
  updated_at TEXT NOT NULL CHECK (updated_at GLOB '????-??-??T??:??:??.???Z')
) STRICT;

CREATE TABLE tracks (
  id TEXT PRIMARY KEY CHECK (id GLOB 'trk_*' AND length(id) = 30),
  album_variant_id TEXT NOT NULL REFERENCES album_variants(id) ON DELETE CASCADE,
  song_id TEXT NOT NULL REFERENCES songs(id) ON DELETE RESTRICT,
  title TEXT NOT NULL CHECK (length(trim(title)) > 0),
  disc_number INTEGER NOT NULL DEFAULT 1 CHECK (disc_number >= 1),
  track_number INTEGER NOT NULL DEFAULT 0 CHECK (track_number >= 0),
  duration_ms INTEGER NOT NULL DEFAULT 0 CHECK (duration_ms >= 0),
  created_at TEXT NOT NULL CHECK (created_at GLOB '????-??-??T??:??:??.???Z'),
  updated_at TEXT NOT NULL CHECK (updated_at GLOB '????-??-??T??:??:??.???Z'),
  genres_json TEXT NOT NULL DEFAULT '[]' CHECK (json_valid(genres_json))
) STRICT;

CREATE INDEX idx_tracks_variant_order ON tracks (album_variant_id, disc_number, track_number);
CREATE INDEX idx_tracks_song_id ON tracks (song_id);

CREATE TABLE media_files (
  id TEXT PRIMARY KEY CHECK (id GLOB 'fil_*' AND length(id) = 30),
  library_id TEXT NOT NULL REFERENCES libraries(id) ON DELETE RESTRICT,
  track_id TEXT REFERENCES tracks(id) ON DELETE SET NULL,
  rel_path TEXT NOT NULL CHECK (length(trim(rel_path)) > 0),
  size_bytes INTEGER NOT NULL CHECK (size_bytes >= 0),
  mtime_ns INTEGER NOT NULL,
  format TEXT NOT NULL DEFAULT '',
  bitrate INTEGER NOT NULL DEFAULT 0 CHECK (bitrate >= 0),
  sample_rate INTEGER NOT NULL DEFAULT 0 CHECK (sample_rate >= 0),
  bit_depth INTEGER NOT NULL DEFAULT 0 CHECK (bit_depth >= 0),
  channels INTEGER NOT NULL DEFAULT 0 CHECK (channels >= 0),
  created_at TEXT NOT NULL CHECK (created_at GLOB '????-??-??T??:??:??.???Z'),
  updated_at TEXT NOT NULL CHECK (updated_at GLOB '????-??-??T??:??:??.???Z'),
  UNIQUE (library_id, rel_path)
) STRICT;

CREATE INDEX idx_media_files_track_id ON media_files (track_id);

CREATE TABLE album_layers (
  album_id TEXT NOT NULL REFERENCES albums(id) ON DELETE CASCADE,
  source TEXT NOT NULL CHECK (length(trim(source)) > 0),
  payload TEXT NOT NULL CHECK (json_valid(payload)),
  updated_at TEXT NOT NULL CHECK (updated_at GLOB '????-??-??T??:??:??.???Z'),
  PRIMARY KEY (album_id, source)
) STRICT;

CREATE TABLE album_variant_layers (
  album_variant_id TEXT NOT NULL REFERENCES album_variants(id) ON DELETE CASCADE,
  source TEXT NOT NULL CHECK (length(trim(source)) > 0),
  payload TEXT NOT NULL CHECK (json_valid(payload)),
  updated_at TEXT NOT NULL CHECK (updated_at GLOB '????-??-??T??:??:??.???Z'),
  PRIMARY KEY (album_variant_id, source)
) STRICT;

CREATE TABLE song_layers (
  song_id TEXT NOT NULL REFERENCES songs(id) ON DELETE CASCADE,
  source TEXT NOT NULL CHECK (length(trim(source)) > 0),
  payload TEXT NOT NULL CHECK (json_valid(payload)),
  updated_at TEXT NOT NULL CHECK (updated_at GLOB '????-??-??T??:??:??.???Z'),
  PRIMARY KEY (song_id, source)
) STRICT;

CREATE TABLE track_layers (
  track_id TEXT NOT NULL REFERENCES tracks(id) ON DELETE CASCADE,
  source TEXT NOT NULL CHECK (length(trim(source)) > 0),
  payload TEXT NOT NULL CHECK (json_valid(payload)),
  updated_at TEXT NOT NULL CHECK (updated_at GLOB '????-??-??T??:??:??.???Z'),
  PRIMARY KEY (track_id, source)
) STRICT;

CREATE TABLE artists (
  id TEXT PRIMARY KEY CHECK (id GLOB 'art_*' AND length(id) = 30),
  name TEXT NOT NULL CHECK (length(trim(name)) > 0),
  normalized_name TEXT NOT NULL CHECK (length(trim(normalized_name)) > 0 AND normalized_name = lower(trim(normalized_name))),
  sort_name TEXT NOT NULL CHECK (length(trim(sort_name)) > 0),
  kind TEXT NOT NULL DEFAULT 'unknown' CHECK (kind IN ('person', 'group', 'persona', 'unknown')),
  created_at TEXT NOT NULL CHECK (created_at GLOB '????-??-??T??:??:??.???Z'),
  updated_at TEXT NOT NULL CHECK (updated_at GLOB '????-??-??T??:??:??.???Z')
) STRICT;

CREATE INDEX idx_artists_normalized_name ON artists (normalized_name);

CREATE TABLE artist_relations (
  source_artist_id TEXT NOT NULL REFERENCES artists(id) ON DELETE CASCADE,
  target_artist_id TEXT NOT NULL REFERENCES artists(id) ON DELETE CASCADE,
  relation TEXT NOT NULL CHECK (relation IN ('member', 'persona')),
  created_at TEXT NOT NULL CHECK (created_at GLOB '????-??-??T??:??:??.???Z'),
  PRIMARY KEY (source_artist_id, target_artist_id, relation),
  CHECK (source_artist_id != target_artist_id)
) STRICT;

CREATE INDEX idx_artist_relations_target_artist_id ON artist_relations (target_artist_id);

CREATE TABLE track_credits (
  track_id TEXT NOT NULL REFERENCES tracks(id) ON DELETE CASCADE,
  artist_id TEXT NOT NULL REFERENCES artists(id) ON DELETE RESTRICT,
  role TEXT NOT NULL CHECK (role IN (
    'primary',
    'featured',
    'guest',
    'producer',
    'engineer',
    'mixer',
    'composer',
    'lyricist',
    'conductor',
    'remixer'
  )),
  position INTEGER NOT NULL CHECK (position >= 0),
  PRIMARY KEY (track_id, artist_id, role)
) STRICT;

CREATE INDEX idx_track_credits_track_order ON track_credits (track_id, position, artist_id);
CREATE INDEX idx_track_credits_artist_role ON track_credits (artist_id, role, track_id);
