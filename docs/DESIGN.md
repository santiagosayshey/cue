# cue

## Contents

- [Why cue Exists](#why-cue-exists)
- [Albums, Songs, and Variants](#albums-songs-and-variants)
- [Artists and Credits](#artists-and-credits)
- [Metadata Layers](#metadata-layers)
- [API](#api)
- [System Architecture](#system-architecture)
- [Configuration and Operations](#configuration-and-operations)
- [Testing](#testing)

## Why cue Exists

Existing self-hosted music servers each break down on a different axis once you care about both library curation and how your files live on disk:

- **Plex** has a strong mobile player (Plexamp), but the server behind it is a closed black box. Its rigid metadata pipeline blurs file tags, cloud matches, and manual edits behind opaque caches and lock flags, and it offers no real desktop client or power-user editing tools.
- **Jellyfin** is open source, but music is bolted onto a movie and TV server. Release types, editions, custom groupings, and multi-role credits get flattened into a generic video-first schema with a heavy metadata pipeline.
- **Navidrome** gets the lightweight, music-focused footprint right, but treats files on disk as the source of truth for metadata. Fixing messy tags or organizing releases means rewriting files, which breaks hardlinked seeds or forces a duplicate library.

`cue` is built to bridge that gap: a small, transparent, music-native server that mounts media read-only, separates file tags from external metadata and manual curation, and designs its own schema and API first so power-user tools and modern players can build on it directly.

## Albums, Songs, and Variants

Most media servers inherit a movie-and-TV assumption: one title maps to one canonical record, and any extra files are just different encodes of the same thing.

Music breaks that assumption constantly. A single album exists across original pressings, audiophile remasters, and multi-disc anniversary box sets with completely different tracklists. A single song exists across a studio album, a greatest-hits compilation, a radio session, and a dozen live recordings. Each of those is a real, distinct thing, yet they still belong to the same underlying album or song.

Servers that ignore this fall into one of two traps: they treat every version as an unrelated entry (fracturing play history and scrobbling `"Where Is My Mind? (2008 MFSL Remaster)"` instead of the song itself), or they collapse editions together and lose what makes each pressing distinct.

`cue` separates the **canonical musical identity** (`Album`, `Song`) from its **variants** (specific editions and recordings), and separates both from the **read-only files on disk** (`MediaFile`).

The canonical version of an album or song is its **original official release by that artist** (for example, *Doolittle* from 1989 rather than an earlier demo tape or a later deluxe reissue, falling back to the earliest known recording for unreleased or bootleg material). That canonical identity is separate from your **preferred variant**, which is simply whichever edition you want to play by default (such as a 24-bit SACD remaster).

```mermaid
flowchart TB
  subgraph AlbumVariants["Album Variants (distinct tracklists, dates, masterings)"]
    AV1["1989 Original CD (15 tracks)"]
    AV2["2008 MFSL Hybrid SACD (24/88.2)"]
    AV3["2014 Doolittle 25 Deluxe (3 discs, 48 tracks)"]
  end

  AV1 --> ALB["Album: Doolittle"]
  AV2 --> ALB
  AV3 --> ALB

  subgraph SongVariants["Song Variants (distinct recordings backed by :ro files)"]
    SV1["Studio cut (Surfer Rosa)"]
    SV2["Compilation cut (Wave of Mutilation)"]
    SV3["Live cut (Brixton Academy, 2009-10-09)"]
  end

  SV1 --> SNG["Song: Where Is My Mind?"]
  SV2 --> SNG
  SV3 --> SNG
```

This model gives us:

- **Clean scrobbling and unified history:** Playing a 2008 MFSL SACD rip or a 2009 live cut still credits the canonical song, without splitting stats across remaster strings.
- **Edition-aware browsing without colliding tracklists:** Clients can show one canonical album with an edition switcher or list pressings separately, while each variant keeps its own discs, tracklist, and mastering details.
- **Disposable, read-only files:** Upgrading an MP3 to FLAC, moving folders, or deleting a file only updates `MediaFile` rows; entities, metadata, play events, ratings, and playlists stay untouched.
- **Native unowned music:** Discovery and download requests live in the exact same schema as owned albums: canonical entities with zero local files until audio lands on disk.

## Artists and Credits

Legacy servers flatten artists into a single mandatory string or ID per album, which creates fake entries like `"Various Artists"` and `"Artist A feat. Artist B"` and hides the real relationships between people, bands, and solo aliases.

`cue` separates **who artists are to each other** from **how they are credited on music**.

### People, Groups, and Personas

Artists form a lightweight graph connecting real people to both their bands and their distinct solo personas:

```mermaid
flowchart LR
  CT["Person: Charles Thompson"] -->|persona| FB["Artist: Frank Black"]
  CT -->|persona| BF["Artist: Black Francis"]
  CT -->|member| PIX["Group: Pixies"]
  CT -->|member| FBC["Group: Frank Black and the Catholics"]

  KD["Person: Kim Deal"] -->|member| PIX
  KD -->|member| BRD["Group: The Breeders"]
  KD -->|member| AMP["Group: The Amps"]
```

Each solo persona (`Frank Black`, `Black Francis`) stays its own artist entry with its own authentic discography and scrobble name, while the underlying person node (`Charles Thompson`, `Kim Deal`) connects every persona, band membership, feature, and production credit in one place.

### Role-Based Credits and Track Inheritance

Albums store no credits at all in the schema. Every credit (`primary`, `featured`, `guest`, `producer`, `engineer`, `composer`, etc.) lives strictly on tracks. When building an album response, the API derives the album's artists and credits directly from its tracks, letting clients decide how to display them (or consuming a derived summary view) without ever duplicating credit data or storing `"Various Artists"`.

Four rules keep credits unambiguous:

- **`primary` drives album ownership:** Only `primary` credits bubble up to an album's derived primary artists and place the album in an artist's main discography.
- **`primary` and `guest` never occur on the same track:** A track is either a `primary` track (belongs to its lead artist's main album discography) or a `guest` track (performs on an album that does not belong to that artist's main discography, such as a solo interlude or a soundtrack cut). `featured` can appear alongside either a `primary` or a `guest` artist.
- **One performing role per artist per track; non-performing roles stack freely:** An artist cannot hold two performing roles on the same track, but can hold non-performing roles alongside a performing one (such as `Metro Boomin` as both `primary` and `producer`).
- **Billing order is explicit:** Credits keep an explicit position rather than sorting alphabetically (`Jay-Z` then `Kanye West`).

This lets artist views stay clean without special cases:

- **No stored `"Various Artists"`:** When an album has zero `primary` credits across its tracks (a soundtrack or multi-artist compilation), it exposes its derived `guest` artists instead. Clients can list those artists directly or build a `"Various Artists"` display label on the fly, without storing a fake artist or polluting any artist's main discography.
- **Clean primary discographies:** Team-up albums appear under every credited `primary` artist, while `featured`, `guest`, and non-performing credits (producer, engineer, composer) surface separately under **Appearances** or **Credits** without interfering with an artist's main discography.

Concrete examples of how this behaves across tricky releases:

| Release / Track | Track Credits | Derived Album Primary Artist(s) | Result |
| --- | --- | --- | --- |
| *Doolittle* (Pixies) | `Pixies` (`primary`) on all tracks | `Pixies` | Standard solo/band album; zero album-vs-track drift. |
| *"Think Fast"* on *Sunburn* | `Dominic Fike` (`primary`), `Weezer` (`featured`) | `Dominic Fike` | *Sunburn* stays Dominic Fike's album; track surfaces under Weezer's features. |
| *"Solo (Reprise)"* on *Blonde* | `André 3000` (`guest`), no `primary` | `Frank Ocean` (from the other 16 tracks) | Track stays honestly credited to André 3000 without turning *Blonde* into a joint album. |
| *Watch the Throne* | `Jay-Z` (`primary`), `Kanye West` (`primary`) | `Jay-Z`, `Kanye West` | Team-up album appears cleanly under both artists. |
| *Heroes and Villains* | `Metro Boomin` (`primary`, `producer`), vocalists (`featured`) | `Metro Boomin` | Producer-led album stays under Metro Boomin while crediting every vocalist. |
| *Pulp Fiction* Soundtrack | Each track's artist (`guest`, plus optional `featured`) | *(none; surfaces `guest` list)* | No fake `"Various Artists"` stored; does not pollute any artist's main discography; every artist gets an Appearance. |
| *Surfer Rosa* | `Pixies` (`primary`), `Steve Albini` (`engineer`) on studio tracks | `Pixies` | Non-performing roles stay accurate per track (e.g. studio vs. bonus BBC tracks) without polluting primary artists. |

If a legacy Subsonic client at the edge expects a single album artist string on a multi-artist compilation, the Subsonic adapter synthesizes one on the wire without storing a fake artist in `cue`.

## Metadata Layers

No single source agrees on music metadata. Embedded file tags are uneven and often jam edition notes into album titles. External databases (MusicBrainz, Discogs, Spotify) each cover different slices well and routinely disagree. Personal libraries also include live bootlegs, sessions, and custom groupings that no external catalog tracks at all.

Rather than picking one winner or rewriting files on disk, `cue` treats every metadata source as a uniform, **source-agnostic layer**. Each layer supplies whatever fields it knows about an album, song, or variant, and the user controls the priority order (defaulting to `user` on top, external sources in the middle, and `file` as the baseline).

```mermaid
flowchart BT
  L1["Layer 1 (e.g. file tags)"] --> Entity["Resolved Entity"]
  L2["Layer 2 (e.g. musicbrainz)"] --> Entity
  LD["..."] --> Entity
  LN["Layer N (e.g. hand edits)"] --> Entity
```

- **Sparse, field-by-field composition.** Each field resolves independently from highest to lowest priority. An unset field falls through to the layer behind it, a value overrides it, and an explicit clear stops fallthrough so a field can be intentionally blanked. List fields (such as credits or genres) replace as a unit when set and fall through intact when unset.

For example, resolving one album variant from lowest to highest priority:

| Layer | `title` | `edition` | `original_date` | `release_type` | `comment` |
| --- | --- | --- | --- | --- | --- |
| `Layer 1` (file tags) | `Doolittle (2008 MFSL SACD)` | *(unset)* | `1989` | *(unset)* | `ripped-by-foo` |
| `Layer 2` (musicbrainz) | `Doolittle` | *(unset)* | `1989` | `album` | *(unset)* |
| `Layer 3` (hand edits) | *(unset)* | `2008 MFSL Hybrid SACD` | *(unset)* | *(unset)* | *(cleared)* |
| **Resolved** | **`Doolittle`** | **`2008 MFSL Hybrid SACD`** | **`1989`** | **`album`** | *(empty)* |

- **Materialized reads, reversible provenance.** Whenever a layer changes, `cue` resolves the stack by priority into the entity's materialized columns so queries stay fast and simple. Underneath, every source stays isolated: purging a provider, changing layer priority, or deleting a user override immediately recomputes the result without re-scanning or touching audio files.
- **Conservative ingestion, aggressive suggestions.** Scanning never guesses or silently merges ambiguous releases; it deterministically fills the `file` layer and places new imports in a review inbox. On top of that safe baseline, `cue` aims for Plex-level suggestion quality (aggressively proposing matches, editions, and groupings via metadata lookups or external tools), while keeping every suggestion explicit and isolated in its own layer. (Ingestion and suggestion workflows will evolve as the system matures.)

## API

`cue` is a headless music engine. It owns library truth, layered metadata, and audio delivery, exposing them through a versioned api contract for external clients.

To make full use of the variant and layer architecture, `cue` builds its own bespoke API first (shown below as `/api/cue`), giving dedicated players, desktop curation tools, CLI scripts, and automation pipelines direct access to both playback and curation. From that richer core, `cue` distills the browsing and streaming subset down into a backwards-compatible Subsonic adapter (`/api/subsonic`) so existing third-party players still work out of the box.

```mermaid
flowchart LR
  Core["cue Server"] --> CueAPI["/api/cue (native OpenAPI + SSE)"]
  Core --> SubAPI["/api/subsonic (compatibility adapter)"]

  CueAPI --> Players["Web / Mobile Players"]
  CueAPI --> Curator["Desktop Curation Tools"]
  CueAPI --> Auto["CLI / MCP Pipelines"]

  SubAPI --> Symf["Symfonium"]
  SubAPI --> Feish["Feishin"]
  SubAPI --> OtherSub["Other Subsonic Clients"]
```

## System Architecture

At runtime, `cue` is a single pipeline turning read-only files on disk (plus optional external sources and manual edits) into resolved metadata endpoints and byte-range audio streams.

### From Disk to Endpoint

```mermaid
flowchart LR
  Media["Media Mounts (:ro)"] --> Scanner["Scanner (WalkDir + reader pool)"]
  Sources["Other Sources (MusicBrainz, User Edits, ...)"] --> Pipe
  Scanner --> Pipe["Write Pipe (Go channel)"]

  Pipe --> Writer["Single SQLite Writer (persist layer + merge)"]
  Writer --> DB[("SQLite (WAL + STRICT + FTS5)")]

  DB --> API["API (/api/cue, /api/subsonic, SSE)"]
  Media --> Streamer["Streamer (ServeContent / future ffmpeg)"]
  Streamer --> API
```

1. **Scan:** A mutex-guarded scanner walks read-only media mounts and diffs `{path, size, mtime}` against stored `MediaFile` rows. Unchanged files are skipped without being opened; new or modified files fan out to a bounded reader pool (tunable per mount for HDD vs. SSD) to extract headers and raw tags.
2. **Write and merge:** Extracted `file` layer data and `MediaFile` records flow into a single write pipe consumed by one SQLite writer goroutine. The writer batches transactions, stores the source's layer rows, runs the pure layer-merge function to refresh materialized entity rows, and cleans up `MediaFile` rows for deleted files without touching entities or play history.
3. **Serve and stream:** HTTP handlers read pre-merged rows straight from SQLite for fast browsing and curation, push live updates over SSE, and resolve audio streams through the streamer directly from the read-only mount with byte-range seeking (`206 Partial Content`).

### Behavioral Composition and the Write Pipe

Rather than tying storage logic into every feature, `cue` decouples its subsystems through small Go behavioral interfaces (`Library`, `Streamer`, `MetadataProvider`) wired together strictly in `main()` via Dependency Injection (zero package globals).

Metadata ingestion follows this same boundary: every source (the file scanner, an external MusicBrainz or Spotify provider, or a manual edit arriving over the API) implements the same metadata handler contract. Each source only knows how to produce normalized layer updates for its own named layer, then hands that work off to the shared write pipe. None of the sources touch SQLite directly, manage locks, or care about layer priority. Adding a new metadata provider, swapping in a different tag reader, or forking the core for another media type stays isolated behind those interfaces.

### Tech Stack

| Component | Choice | Why |
| --- | --- | --- |
| **Server runtime** | Go (single binary, pure Go) | Fast I/O concurrency, tiny footprint, no CGO cross-compilation pain. |
| **Database** | SQLite via `modernc.org/sqlite` | Embedded, zero external DB ops; WAL mode, `STRICT` tables, FTS5 search, pre-migration auto-backup, single writer goroutine. |
| **Queries & migrations** | `sqlc` + Atlas | Raw SQL with compile-time type-safe Go generation (`sqlc`) and declarative `schema.sql` diff migrations (Atlas). |
| **Concurrency & jobs** | River (`riversqlite`) + Go channels | River handles durable queues, periodic schedules, uniqueness, and retries in its own `jobs.db` (no hand-rolled dispatcher/cron, zero Redis); Go channels handle the in-process write pipe. |
| **Audio streaming** | `http.ServeContent` (future `ffmpeg`) | Native HTTP `Range` (`206 Partial Content`) direct play out of the box, with future on-the-fly transcoding isolated behind the streamer interface. |
| **Code discipline** | `golangci-lint` | Enforces strict DI and zero hidden state (`gochecknoglobals`, `gochecknoinits`, `depguard`). |

## Configuration and Operations

### Declarative Configuration (IaC)

All server configuration lives in a single GitOps-friendly `config.yaml` (libraries, media paths, scan schedules and worker counts, metadata layer priority order, and optional external providers), with secrets referenced via environment variables so the config file stays safe to commit.

There is no mutable Web UI for server settings. Keeping configuration strictly declarative eliminates split-brain state between database settings and config files and avoids maintaining an admin-settings surface. A read-only status endpoint exposes loaded configuration (with secrets redacted), mount health, and active jobs for inspection. Invalid configuration fails fast on startup.

### Safe Config Changes

`cue` uses a **restart-to-apply** model rather than hot-reloading worker pools and job schedules mid-flight. Because the Go binary restarts in milliseconds, configuration changes apply atomically and predictably:

- **Adding a library:** Registers the library on boot and queues a scan.
- **Removing a library:** Stops scanning it without deleting existing entities, metadata layers, or play history. Permanent cleanup requires an explicit prune command (`cue library prune`), protecting against accidental edits or commented-out blocks.
- **Missing or empty mount:** If a configured media path is missing or suddenly empty (such as a NAS mount not yet ready on container boot), scanning aborts with an error instead of treating every file as deleted.
- **Reordering metadata layers:** Detected on startup and triggers a fast SQLite-only recompute across existing layers without rescanning audio files.
- **Disabling a metadata provider:** Halts future lookups while keeping existing rows from that layer intact unless explicitly purged.

### Zero Built-In Authentication

`cue` does not implement user accounts, login flows, password storage, or sessions. Authentication belongs at the network edge (Tailscale, reverse proxy with Authelia or Authentik), with optional `Remote-User` header support when per-user play state is needed.

### Data Layout, Read-Only Media, and Upgrade Safety

- **Read-only media:** `cue` only opens media paths read-only (`O_RDONLY`). In Docker and production, media directories should be mounted `:ro` for kernel-level protection; on startup, `cue` checks mount flags and logs a warning if a media path is writable (warning rather than hard-failing so local development and temp-directory test fixtures keep working cleanly).
- **Separated app state:** The writable app data directory holds `cue.db` (irreplaceable curated metadata and play history) separate from `jobs.db` (disposable River queue state) and cached artwork.
- **Pre-migration backups:** Before Atlas applies any schema migration to `cue.db`, `cue` automatically snapshots a backup copy so upgrades remain safe and reversible.

## Testing

`cue` follows a two-tier testing model designed to stay fast, zero-mock, and resilient to internal refactors.

### Tier 1: Black-Box Contract Tests

The primary test suite tests `cue` strictly from the outside as a running server. Because `cue` wires all dependencies via DI and uses embedded SQLite, every test starts an isolated real server in-process using Go's standard library (`t.TempDir()`, `httptest.NewServer`, real `cue.db` and `jobs.db`, and local `httptest.Server` fakes for external providers like MusicBrainz) with plain `go test ./...`.

Contract tests exercise observable guarantees across the filesystem and HTTP boundary:

- **Idempotent scanning:** Rescanning unchanged files creates zero duplicates.
- **Non-destructive layer updates:** Updating tags on disk refreshes the `file` layer in place without touching higher layers; deleting a user override reverts cleanly to the layer below.
- **Deletion hygiene and mount safety:** Removing a file drops only its `MediaFile` row while preserving entities, layers, and play history; a missing or empty mount aborts scanning safely.
- **Credit invariants:** Performing role rules (`primary` vs. `guest` vs. `featured`) and derived album artists hold across solo albums, features, guest cuts, team-ups, and soundtracks.
- **Byte-range streaming:** Audio endpoints honor HTTP `Range` (`206 Partial Content`) and return exact bytes from the read-only fixture.

Because contract tests never reach into internal packages or mock out storage, entire subsystems (such as swapping tag readers or rewriting the scanner) can be replaced without touching the test suite.

### Tier 2: Pure Unit Tests

Targeted unit tests (still zero mocks, pure `input -> output`) cover high-branching pure logic directly:

- Sparse metadata layer resolution (unset, value, explicit clear, list replacement, priority reordering).
- Credit validation and derived album artist rules.
- Tag and date normalization quirks (mixed disc formats, ISO dates, raw tag edge cases).
