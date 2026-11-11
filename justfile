set dotenv-load

default:
    @just --list

# start local Postgres and install Latchkey's schema and roles; `just infra down [volumes]` stops it (CONTAINER_ENGINE=podman for Podman)
infra mode="up" scope="":
    #!/usr/bin/env bash
    set -euo pipefail
    compose() { bash scripts/container.sh compose "$@"; }
    if [ "{{ mode }}" = down ]; then
      compose down {{ if scope == "volumes" { "-v" } else { "" } }}
      exit
    fi
    compose up -d --wait
    # install.sql creates roles, so run it once per volume
    if [ -z "$(compose exec -T postgres psql -U latchkey -d latchkey -tAc "select 1 from pg_roles where rolname = 'latchkey_owner'")" ]; then
      compose exec -T postgres psql -q -U latchkey -d latchkey -v owner_pw=latchkey -v app_pw=latchkey -f - < datastore/postgres/install.sql
    fi

# apply Postgres migrations to the local database as latchkey_owner
migrate:
    go run github.com/pressly/goose/v3/cmd/goose@v3.27.3 -dir datastore/postgres/migrations postgres \
      "postgresql://latchkey_owner:latchkey@localhost:${LATCHKEY_POSTGRES_PORT:-5436}/latchkey?sslmode=disable" up

# regenerate all checked-in generated code
gen: proto

# generate protobuf and ConnectRPC Go stubs
proto:
    buf generate

# lint protobuf definitions
proto-lint:
    buf lint

# format protobuf definitions
proto-format mode="fix":
    buf format {{ if mode == "check" { "-d --exit-code" } else { "-w" } }}

# verify generated protobuf files are up to date: changed, deleted and new files all fail
proto-check:
    #!/usr/bin/env bash
proto-check:
    buf generate
    test -z "$(git status --porcelain -- api)" || { git status --short -- api; git diff -- api; exit 1; }
    untracked="$(git ls-files --others --exclude-standard -- api)"
    if [ -n "$untracked" ]; then echo "untracked generated files:"; echo "$untracked"; exit 1; fi

# run all formatters; `just format check` reports without fixing
format mode="fix": (go-format mode) (proto-format mode)

# run all linters; `just lint check` reports without fixing
lint mode="fix": (go-lint mode) proto-lint

# gofumpt + goimports (settings in .golangci.yaml)
go-format mode="fix":
    golangci-lint fmt {{ if mode == "check" { "--diff " } else { "" } }}./...

# Go linters
go-lint mode="fix":
    golangci-lint run {{ if mode == "check" { "" } else { "--fix " } }}./...

# Go unit tests
test:
    go test ./...

# tidy go.mod and go.sum
tidy:
    go mod tidy

# serve the docs site locally
docs:
    cd docs && pnpm install && pnpm dev
