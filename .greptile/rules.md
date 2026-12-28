# Greptile Review Rules (`cue`)

Be concise and direct. Stay quiet on clean PRs, and skip formatting, import ordering, or lint checks already enforced by `golangci-lint` and CI.

## Severity

- **P0/P1 (blocking):** bugs, data loss, broken upgrades or migrations, security flaws, broken tests, stale or contradicted in-repo `docs/`, or repo invariant violations.
- **P2 (non-blocking):** refactoring, duplication cleanup, and minor maintainability improvements.

## Repo Invariants

- **Migrations:** Never edit already-applied Atlas migrations under `internal/database/migrations/`. Schema changes must land in a new migration safe for non-empty SQLite `STRICT` tables, preserving the automatic pre-migration backup on `cue.db`.
- **Read-only media and config safety:** Open media paths `O_RDONLY` only and never mutate audio files or media folders. Configuration is declarative via `config.yaml` (restart-to-apply); never auto-wipe entities, layers, or play history on removed libraries or missing/empty mounts.
- **Strict DI and write pipe:** Zero package globals (outside approved `embed.FS` and sentinel errors) and zero `init()` functions. All `cue.db` writes must flow through the single SQLite writer / write pipe, keeping River job state isolated in `jobs.db`.
- **Credits:** Albums store no credits at all; every credit lives on tracks and album artists are derived. `primary` and `guest` never co-occur on the same track, and an artist holds at most one performing role per track.
- **API and docs:** Keep `/api/cue` handlers (Huma) and committed `openapi.yaml` in sync. Flag changes whose behavior, defaults, or constraints contradict `docs/DESIGN.md` or `docs/LOGGING.md`, even if the PR claims no doc updates are needed. Docs describe how the system works now, not history.
- **Copy:** Do not use em dashes in docs, comments, or user-facing strings.
