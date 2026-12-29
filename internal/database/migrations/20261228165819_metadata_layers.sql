-- Disable the enforcement of foreign-keys constraints
PRAGMA foreign_keys = off;
-- Create "new_albums" table
CREATE TABLE `new_albums` (
  `id` text NOT NULL,
  `title` text NOT NULL,
  `created_at` text NOT NULL,
  `updated_at` text NOT NULL,
  `release_year` integer NULL,
  `genres_json` text NOT NULL DEFAULT '[]',
  PRIMARY KEY (`id`),
  CHECK (id GLOB 'alb_*' AND length(id) = 30),
  CHECK (length(trim(title)) > 0),
  CHECK (created_at GLOB '????-??-??T??:??:??.???Z'),
  CHECK (updated_at GLOB '????-??-??T??:??:??.???Z'),
  CHECK (release_year IS NULL OR release_year > 0),
  CHECK (json_valid(genres_json))
) STRICT;
-- Copy rows from old table "albums" to new temporary table "new_albums"
INSERT INTO `new_albums` (`id`, `title`, `created_at`, `updated_at`) SELECT `id`, `title`, `created_at`, `updated_at` FROM `albums`;
-- Drop "albums" table after copying rows
DROP TABLE `albums`;
-- Rename temporary table "new_albums" to "albums"
ALTER TABLE `new_albums` RENAME TO `albums`;
-- Create "new_album_variants" table
CREATE TABLE `new_album_variants` (
  `id` text NOT NULL,
  `album_id` text NOT NULL,
  `title` text NOT NULL,
  `created_at` text NOT NULL,
  `updated_at` text NOT NULL,
  `edition` text NULL,
  `release_year` integer NULL,
  PRIMARY KEY (`id`),
  CONSTRAINT `0` FOREIGN KEY (`album_id`) REFERENCES `albums` (`id`) ON UPDATE NO ACTION ON DELETE CASCADE,
  CHECK (id GLOB 'var_*' AND length(id) = 30),
  CHECK (length(trim(title)) > 0),
  CHECK (created_at GLOB '????-??-??T??:??:??.???Z'),
  CHECK (updated_at GLOB '????-??-??T??:??:??.???Z'),
  CHECK (edition IS NULL OR length(trim(edition)) > 0),
  CHECK (release_year IS NULL OR release_year > 0)
) STRICT;
-- Copy rows from old table "album_variants" to new temporary table "new_album_variants"
INSERT INTO `new_album_variants` (`id`, `album_id`, `title`, `created_at`, `updated_at`) SELECT `id`, `album_id`, `title`, `created_at`, `updated_at` FROM `album_variants`;
-- Drop "album_variants" table after copying rows
DROP TABLE `album_variants`;
-- Rename temporary table "new_album_variants" to "album_variants"
ALTER TABLE `new_album_variants` RENAME TO `album_variants`;
-- Create index "idx_album_variants_album_id" to table: "album_variants"
CREATE INDEX `idx_album_variants_album_id` ON `album_variants` (`album_id`);
-- Create "new_tracks" table
CREATE TABLE `new_tracks` (
  `id` text NOT NULL,
  `album_variant_id` text NOT NULL,
  `song_id` text NOT NULL,
  `title` text NOT NULL,
  `disc_number` integer NOT NULL DEFAULT 1,
  `track_number` integer NOT NULL DEFAULT 0,
  `duration_ms` integer NOT NULL DEFAULT 0,
  `created_at` text NOT NULL,
  `updated_at` text NOT NULL,
  `genres_json` text NOT NULL DEFAULT '[]',
  PRIMARY KEY (`id`),
  CONSTRAINT `0` FOREIGN KEY (`song_id`) REFERENCES `songs` (`id`) ON UPDATE NO ACTION ON DELETE RESTRICT,
  CONSTRAINT `1` FOREIGN KEY (`album_variant_id`) REFERENCES `album_variants` (`id`) ON UPDATE NO ACTION ON DELETE CASCADE,
  CHECK (id GLOB 'trk_*' AND length(id) = 30),
  CHECK (length(trim(title)) > 0),
  CHECK (disc_number >= 1),
  CHECK (track_number >= 0),
  CHECK (duration_ms >= 0),
  CHECK (created_at GLOB '????-??-??T??:??:??.???Z'),
  CHECK (updated_at GLOB '????-??-??T??:??:??.???Z'),
  CHECK (json_valid(genres_json))
) STRICT;
-- Copy rows from old table "tracks" to new temporary table "new_tracks"
INSERT INTO `new_tracks` (`id`, `album_variant_id`, `song_id`, `title`, `disc_number`, `track_number`, `duration_ms`, `created_at`, `updated_at`) SELECT `id`, `album_variant_id`, `song_id`, `title`, `disc_number`, `track_number`, `duration_ms`, `created_at`, `updated_at` FROM `tracks`;
-- Drop "tracks" table after copying rows
DROP TABLE `tracks`;
-- Rename temporary table "new_tracks" to "tracks"
ALTER TABLE `new_tracks` RENAME TO `tracks`;
-- Create index "idx_tracks_variant_order" to table: "tracks"
CREATE INDEX `idx_tracks_variant_order` ON `tracks` (`album_variant_id`, `disc_number`, `track_number`);
-- Create index "idx_tracks_song_id" to table: "tracks"
CREATE INDEX `idx_tracks_song_id` ON `tracks` (`song_id`);
-- Create "album_layers" table
CREATE TABLE `album_layers` (
  `album_id` text NOT NULL,
  `source` text NOT NULL,
  `payload` text NOT NULL,
  `updated_at` text NOT NULL,
  PRIMARY KEY (`album_id`, `source`),
  CONSTRAINT `0` FOREIGN KEY (`album_id`) REFERENCES `albums` (`id`) ON UPDATE NO ACTION ON DELETE CASCADE,
  CHECK (length(trim(source)) > 0),
  CHECK (json_valid(payload)),
  CHECK (updated_at GLOB '????-??-??T??:??:??.???Z')
) STRICT;
-- Create "album_variant_layers" table
CREATE TABLE `album_variant_layers` (
  `album_variant_id` text NOT NULL,
  `source` text NOT NULL,
  `payload` text NOT NULL,
  `updated_at` text NOT NULL,
  PRIMARY KEY (`album_variant_id`, `source`),
  CONSTRAINT `0` FOREIGN KEY (`album_variant_id`) REFERENCES `album_variants` (`id`) ON UPDATE NO ACTION ON DELETE CASCADE,
  CHECK (length(trim(source)) > 0),
  CHECK (json_valid(payload)),
  CHECK (updated_at GLOB '????-??-??T??:??:??.???Z')
) STRICT;
-- Create "song_layers" table
CREATE TABLE `song_layers` (
  `song_id` text NOT NULL,
  `source` text NOT NULL,
  `payload` text NOT NULL,
  `updated_at` text NOT NULL,
  PRIMARY KEY (`song_id`, `source`),
  CONSTRAINT `0` FOREIGN KEY (`song_id`) REFERENCES `songs` (`id`) ON UPDATE NO ACTION ON DELETE CASCADE,
  CHECK (length(trim(source)) > 0),
  CHECK (json_valid(payload)),
  CHECK (updated_at GLOB '????-??-??T??:??:??.???Z')
) STRICT;
-- Create "track_layers" table
CREATE TABLE `track_layers` (
  `track_id` text NOT NULL,
  `source` text NOT NULL,
  `payload` text NOT NULL,
  `updated_at` text NOT NULL,
  PRIMARY KEY (`track_id`, `source`),
  CONSTRAINT `0` FOREIGN KEY (`track_id`) REFERENCES `tracks` (`id`) ON UPDATE NO ACTION ON DELETE CASCADE,
  CHECK (length(trim(source)) > 0),
  CHECK (json_valid(payload)),
  CHECK (updated_at GLOB '????-??-??T??:??:??.???Z')
) STRICT;
-- Enable back the enforcement of foreign-keys constraints
PRAGMA foreign_keys = on;
