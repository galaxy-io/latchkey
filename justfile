set dotenv-load

default:
    @just --list

# start local Postgres and install Latchkey's schema and roles; `just infra down [volumes]` stops it
infra mode="up" scope="":
    #!/usr/bin/env bash
    set -euo pipefail
    if [ "{{ mode }}" = down ]; then
      docker compose down {{ if scope == "volumes" { "-v" } else { "" } }}
      exit
    fi
    docker compose up -d --wait
    # install.sql creates roles, so run it once per volume
    if [ -z "$(docker compose exec -T postgres psql -U latchkey -d latchkey -tAc "select 1 from pg_roles where rolname = 'latchkey_owner'")" ]; then
      docker compose exec -T postgres psql -q -U latchkey -d latchkey -v owner_pw=latchkey -v app_pw=latchkey -f - < datastore/postgres/install.sql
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
    set -euo pipefail
    buf generate
    git diff --exit-code -- api
    untracked="$(git ls-files --others --exclude-standard -- api)"
    if [ -n "$untracked" ]; then echo "untracked generated files:"; echo "$untracked"; exit 1; fi

# run all formatters; `just format check` reports without fixing
format mode="fix": (proto-format mode)

# run all linters
lint: proto-lint

# serve the docs site locally
docs:
    cd docs && pnpm install && pnpm dev
