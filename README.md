# cue

`cue` is a headless Go and SQLite music server built for self-hosted libraries that stay strictly read-only on disk. It models albums and songs as canonical identities with distinct editions and recordings, resolves metadata from composable source-agnostic layers, derives album artists cleanly from track-level role credits, and exposes a versioned OpenAPI contract with Subsonic compatibility at the edge.

## Under the Hood

Start with [docs/DESIGN.md](./docs/DESIGN.md) for how `cue` works underneath: the domain model, artist and credit rules, metadata layering, API boundary, runtime architecture, configuration, and testing strategy.

## Project Scope

`cue` is open source and designed around small, forkable Go interfaces, but it is built strictly for my own setup. It does not accept unsolicited feature requests or maintain third-party integrations; feel free to fork and adapt it to your own needs.

## License

Licensed under the [GNU Affero General Public License v3.0](./LICENSE).
