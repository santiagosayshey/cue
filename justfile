set shell := ["bash", "-euo", "pipefail", "-c"]

# Build all packages as pure Go (zero CGO)
build:
    CGO_ENABLED=0 go build ./...

# Build to dist/cue and run locally using dist/config.yaml
dev:
    mkdir -p dist
    CGO_ENABLED=0 go build -o dist/cue ./cmd/cue
    ./dist/cue serve --config dist/config.yaml

# Run all unit and contract tests with race detection
test:
    go test -race ./...

# Run golangci-lint across the repository
lint:
    golangci-lint run

# Regenerate sqlc Go query bindings
sqlc:
    sqlc generate

# Generate a new Atlas SQL migration from internal/database/schema.sql
migrate-diff name:
    atlas migrate diff {{name}} --env local

# Export the live OpenAPI 3.1 contract to openapi.yaml
openapi:
    go run ./cmd/cue openapi --out openapi.yaml

# Run all local CI checks (build, lint, test, codegen drift)
check: build lint test
    sqlc generate
    atlas migrate validate --env local
    go run ./cmd/cue openapi --out openapi.yaml
    git diff --exit-code
    test -z "$(git status --porcelain internal/database/sqlcgen openapi.yaml)"
