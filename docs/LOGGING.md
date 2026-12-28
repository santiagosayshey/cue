# Logging

`cue` uses Go's standard library `log/slog` with strict dependency injection.

## Rules

- **Inject `*slog.Logger` explicitly.** Construct the logger in `cmd/cue/main.go` and pass it into constructors. Never use global `slog.Info`/`slog.Default`, stdlib `log`, or `fmt.Print*` in application packages.
- **Always use context-aware methods.** Call `InfoContext`, `WarnContext`, `ErrorContext`, and `DebugContext` so request or job context flows cleanly.
- **Keep messages static.** Write short, lowercase, static message strings (for example `"server started"` or `"migration applied"`). Put variable values in structured attributes, never via `fmt.Sprintf`.
- **Use `snake_case` attribute keys.** Keep keys consistent across packages (for example `library_name`, `file_path`, `migration_version`, `duration_ms`).
- **Never log secrets.** Redact tokens, API keys, and credentials before emitting config or request logs.
- **Pick levels intentionally:**
  - `Debug`: high-volume scanner or query diagnostics.
  - `Info`: lifecycle milestones (startup, shutdown, migrations, scan completion).
  - `Warn`: recoverable issues (writable media mount, skipped corrupt file).
  - `Error`: failures that require operator attention or abort an operation.
