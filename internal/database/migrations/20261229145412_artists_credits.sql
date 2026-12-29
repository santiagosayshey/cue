-- Create "artists" table
CREATE TABLE `artists` (
  `id` text NOT NULL,
  `name` text NOT NULL,
  `normalized_name` text NOT NULL,
  `sort_name` text NOT NULL,
  `kind` text NOT NULL DEFAULT 'unknown',
  `created_at` text NOT NULL,
  `updated_at` text NOT NULL,
  PRIMARY KEY (`id`),
  CHECK (id GLOB 'art_*' AND length(id) = 30),
  CHECK (length(trim(name)) > 0),
  CHECK (length(trim(normalized_name)) > 0 AND normalized_name = lower(trim(normalized_name))),
  CHECK (length(trim(sort_name)) > 0),
  CHECK (kind IN ('person', 'group', 'persona', 'unknown')),
  CHECK (created_at GLOB '????-??-??T??:??:??.???Z'),
  CHECK (updated_at GLOB '????-??-??T??:??:??.???Z')
) STRICT;
-- Create index "idx_artists_normalized_name" to table: "artists"
CREATE INDEX `idx_artists_normalized_name` ON `artists` (`normalized_name`);
-- Create "artist_relations" table
CREATE TABLE `artist_relations` (
  `source_artist_id` text NOT NULL,
  `target_artist_id` text NOT NULL,
  `relation` text NOT NULL,
  `created_at` text NOT NULL,
  PRIMARY KEY (`source_artist_id`, `target_artist_id`, `relation`),
  CONSTRAINT `0` FOREIGN KEY (`target_artist_id`) REFERENCES `artists` (`id`) ON UPDATE NO ACTION ON DELETE CASCADE,
  CONSTRAINT `1` FOREIGN KEY (`source_artist_id`) REFERENCES `artists` (`id`) ON UPDATE NO ACTION ON DELETE CASCADE,
  CHECK (relation IN ('member', 'persona')),
  CHECK (created_at GLOB '????-??-??T??:??:??.???Z'),
  CHECK (source_artist_id != target_artist_id)
) STRICT;
-- Create index "idx_artist_relations_target_artist_id" to table: "artist_relations"
CREATE INDEX `idx_artist_relations_target_artist_id` ON `artist_relations` (`target_artist_id`);
-- Create "track_credits" table
CREATE TABLE `track_credits` (
  `track_id` text NOT NULL,
  `artist_id` text NOT NULL,
  `role` text NOT NULL,
  `position` integer NOT NULL,
  PRIMARY KEY (`track_id`, `artist_id`, `role`),
  CONSTRAINT `0` FOREIGN KEY (`artist_id`) REFERENCES `artists` (`id`) ON UPDATE NO ACTION ON DELETE RESTRICT,
  CONSTRAINT `1` FOREIGN KEY (`track_id`) REFERENCES `tracks` (`id`) ON UPDATE NO ACTION ON DELETE CASCADE,
  CHECK (role IN (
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
  CHECK (position >= 0)
) STRICT;
-- Create index "idx_track_credits_track_order" to table: "track_credits"
CREATE INDEX `idx_track_credits_track_order` ON `track_credits` (`track_id`, `position`, `artist_id`);
-- Create index "idx_track_credits_artist_role" to table: "track_credits"
CREATE INDEX `idx_track_credits_artist_role` ON `track_credits` (`artist_id`, `role`, `track_id`);
