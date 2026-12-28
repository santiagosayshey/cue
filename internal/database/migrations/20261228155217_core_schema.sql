-- Create "libraries" table
CREATE TABLE `libraries` (
  `id` text NOT NULL,
  `root_path` text NOT NULL,
  `created_at` text NOT NULL,
  `updated_at` text NOT NULL,
  PRIMARY KEY (`id`),
  CHECK (length(trim(id)) > 0),
  CHECK (length(trim(root_path)) > 0),
  CHECK (created_at GLOB '????-??-??T??:??:??.???Z'),
  CHECK (updated_at GLOB '????-??-??T??:??:??.???Z')
) STRICT;
-- Create "albums" table
CREATE TABLE `albums` (
  `id` text NOT NULL,
  `title` text NOT NULL,
  `created_at` text NOT NULL,
  `updated_at` text NOT NULL,
  PRIMARY KEY (`id`),
  CHECK (id GLOB 'alb_*' AND length(id) = 30),
  CHECK (length(trim(title)) > 0),
  CHECK (created_at GLOB '????-??-??T??:??:??.???Z'),
  CHECK (updated_at GLOB '????-??-??T??:??:??.???Z')
) STRICT;
-- Create "album_variants" table
CREATE TABLE `album_variants` (
  `id` text NOT NULL,
  `album_id` text NOT NULL,
  `title` text NOT NULL,
  `created_at` text NOT NULL,
  `updated_at` text NOT NULL,
  PRIMARY KEY (`id`),
  CONSTRAINT `0` FOREIGN KEY (`album_id`) REFERENCES `albums` (`id`) ON UPDATE NO ACTION ON DELETE CASCADE,
  CHECK (id GLOB 'var_*' AND length(id) = 30),
  CHECK (length(trim(title)) > 0),
  CHECK (created_at GLOB '????-??-??T??:??:??.???Z'),
  CHECK (updated_at GLOB '????-??-??T??:??:??.???Z')
) STRICT;
-- Create index "idx_album_variants_album_id" to table: "album_variants"
CREATE INDEX `idx_album_variants_album_id` ON `album_variants` (`album_id`);
-- Create "songs" table
CREATE TABLE `songs` (
  `id` text NOT NULL,
  `title` text NOT NULL,
  `created_at` text NOT NULL,
  `updated_at` text NOT NULL,
  PRIMARY KEY (`id`),
  CHECK (id GLOB 'sng_*' AND length(id) = 30),
  CHECK (length(trim(title)) > 0),
  CHECK (created_at GLOB '????-??-??T??:??:??.???Z'),
  CHECK (updated_at GLOB '????-??-??T??:??:??.???Z')
) STRICT;
-- Create "tracks" table
CREATE TABLE `tracks` (
  `id` text NOT NULL,
  `album_variant_id` text NOT NULL,
  `song_id` text NOT NULL,
  `title` text NOT NULL,
  `disc_number` integer NOT NULL DEFAULT 1,
  `track_number` integer NOT NULL DEFAULT 0,
  `duration_ms` integer NOT NULL DEFAULT 0,
  `created_at` text NOT NULL,
  `updated_at` text NOT NULL,
  PRIMARY KEY (`id`),
  CONSTRAINT `0` FOREIGN KEY (`song_id`) REFERENCES `songs` (`id`) ON UPDATE NO ACTION ON DELETE RESTRICT,
  CONSTRAINT `1` FOREIGN KEY (`album_variant_id`) REFERENCES `album_variants` (`id`) ON UPDATE NO ACTION ON DELETE CASCADE,
  CHECK (id GLOB 'trk_*' AND length(id) = 30),
  CHECK (length(trim(title)) > 0),
  CHECK (disc_number >= 1),
  CHECK (track_number >= 0),
  CHECK (duration_ms >= 0),
  CHECK (created_at GLOB '????-??-??T??:??:??.???Z'),
  CHECK (updated_at GLOB '????-??-??T??:??:??.???Z')
) STRICT;
-- Create index "idx_tracks_variant_order" to table: "tracks"
CREATE INDEX `idx_tracks_variant_order` ON `tracks` (`album_variant_id`, `disc_number`, `track_number`);
-- Create index "idx_tracks_song_id" to table: "tracks"
CREATE INDEX `idx_tracks_song_id` ON `tracks` (`song_id`);
-- Create "media_files" table
CREATE TABLE `media_files` (
  `id` text NOT NULL,
  `library_id` text NOT NULL,
  `track_id` text NULL,
  `rel_path` text NOT NULL,
  `size_bytes` integer NOT NULL,
  `mtime_ns` integer NOT NULL,
  `format` text NOT NULL DEFAULT '',
  `bitrate` integer NOT NULL DEFAULT 0,
  `sample_rate` integer NOT NULL DEFAULT 0,
  `bit_depth` integer NOT NULL DEFAULT 0,
  `channels` integer NOT NULL DEFAULT 0,
  `created_at` text NOT NULL,
  `updated_at` text NOT NULL,
  PRIMARY KEY (`id`),
  CONSTRAINT `0` FOREIGN KEY (`track_id`) REFERENCES `tracks` (`id`) ON UPDATE NO ACTION ON DELETE SET NULL,
  CONSTRAINT `1` FOREIGN KEY (`library_id`) REFERENCES `libraries` (`id`) ON UPDATE NO ACTION ON DELETE RESTRICT,
  CHECK (id GLOB 'fil_*' AND length(id) = 30),
  CHECK (length(trim(rel_path)) > 0),
  CHECK (size_bytes >= 0),
  CHECK (bitrate >= 0),
  CHECK (sample_rate >= 0),
  CHECK (bit_depth >= 0),
  CHECK (channels >= 0),
  CHECK (created_at GLOB '????-??-??T??:??:??.???Z'),
  CHECK (updated_at GLOB '????-??-??T??:??:??.???Z')
) STRICT;
-- Create index "media_files_library_id_rel_path" to table: "media_files"
CREATE UNIQUE INDEX `media_files_library_id_rel_path` ON `media_files` (`library_id`, `rel_path`);
-- Create index "idx_media_files_track_id" to table: "media_files"
CREATE INDEX `idx_media_files_track_id` ON `media_files` (`track_id`);
