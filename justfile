set dotenv-load

default:
    @just --list

# start local Postgres and the token issuer, and install Latchkey's schema and roles; `just infra down [volumes]` stops it (CONTAINER_ENGINE=podman for Podman)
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
    # the issuer's image has no shell for a healthcheck, so wait for it from here
    for _ in $(seq 1 60); do
      curl -sf "http://localhost:${LATCHKEY_ISSUER_PORT:-8089}/isalive" > /dev/null && exit 0
      sleep 0.5
    done
    echo "the token issuer did not start; see: bash scripts/container.sh compose logs issuer" >&2
    exit 1

# apply migrations to the local database as latchkey_owner, the way `server -migrate` does in a deploy
migrate:
    LATCHKEY_POSTGRES_DSN="postgresql://latchkey_owner:latchkey@localhost:${LATCHKEY_POSTGRES_PORT:-5436}/latchkey?sslmode=disable" \
      go run ./cmd/server -migrate

# run the server on SQLite (.local/latchkey.db), trusting tokens from the issuer `just infra` starts
serve:
    #!/usr/bin/env bash
    set -euo pipefail
    export LATCHKEY_DATASTORE=sqlite LATCHKEY_SQLITE_PATH=.local/latchkey.db
    export LATCHKEY_SERVICE_ISSUER="http://localhost:${LATCHKEY_ISSUER_PORT:-8089}/dev" LATCHKEY_OIDC_AUDIENCE=latchkey
    # People sign in to the admin UI through the issuer's users login page. Sign in as admin to
    # be the acme tenant's first Admin.
    export LATCHKEY_OIDC_ISSUER="http://localhost:${LATCHKEY_ISSUER_PORT:-8089}/users" LATCHKEY_OIDC_TENANT_CLAIM=tenant
    export LATCHKEY_UI_OIDC_CLIENT_ID="${LATCHKEY_UI_OIDC_CLIENT_ID:-latchkey-ui}"
    export LATCHKEY_BOOTSTRAP_TENANT="${LATCHKEY_BOOTSTRAP_TENANT:-acme}" LATCHKEY_BOOTSTRAP_ADMIN="${LATCHKEY_BOOTSTRAP_ADMIN:-user:admin}"
    export LATCHKEY_DOMAINS="${LATCHKEY_DOMAINS:-filament=service:filament}"
    export LATCHKEY_OPERATORS="${LATCHKEY_OPERATORS:-service:operator}"
    go run ./cmd/server -migrate
    go run ./cmd/server

# print a token from the local issuer for a service, such as `just token operator`
token service="filament":
    #!/usr/bin/env bash
    set -euo pipefail
    curl -sf -d grant_type=client_credentials -d client_id={{ service }} -d client_secret=dev \
      "http://localhost:${LATCHKEY_ISSUER_PORT:-8089}/dev/token" | jq -er .access_token

# regenerate all checked-in generated code
gen: proto sqlc ui-gen

sqlc_cmd := "go run github.com/sqlc-dev/sqlc/cmd/sqlc@v1.31.1"

# generate the Go code for the datastore queries
sqlc:
    {{ sqlc_cmd }} generate -f datastore/postgres/sqlc.yaml
    {{ sqlc_cmd }} generate -f datastore/sqlite/sqlc.yaml

# verify generated query code is up to date: changed, deleted and new files all fail
sqlc-check: sqlc
    #!/usr/bin/env bash
    set -euo pipefail
    # an assignment keeps git's exit status, so set -e stops on a git failure
    changes="$(git status --porcelain -- datastore/postgres/sqlcgen datastore/sqlite/sqlcgen)"
    if [ -n "$changes" ]; then echo "generated query code is out of date:"; echo "$changes"; git diff -- datastore/postgres/sqlcgen datastore/sqlite/sqlcgen; exit 1; fi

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
    # an assignment keeps git's exit status, so set -e stops on a git failure
    changes="$(git status --porcelain -- api)"
    if [ -n "$changes" ]; then echo "generated files are out of date:"; echo "$changes"; git diff -- api; exit 1; fi

# run all formatters; `just format check` reports without fixing
format mode="fix": (go-format mode) (ui-format mode) (proto-format mode)

# run all linters; `just lint check` reports without fixing
lint mode="fix": (go-lint mode) (ui-lint mode) proto-lint

# gofumpt + goimports (settings in .golangci.yaml)
go-format mode="fix":
    golangci-lint fmt {{ if mode == "check" { "--diff " } else { "" } }}./...

# Go linters
go-lint mode="fix":
    golangci-lint run {{ if mode == "check" { "" } else { "--fix " } }}./...

# Go unit tests
test:
    go test ./...

# run the integration tests; Testcontainers starts what they need, such as Postgres
test-integration:
    bash scripts/container.sh exec go test -count=1 -tags integration ./...

# tidy go.mod and go.sum
tidy:
    go mod tidy

# run the admin UI dev server on :5175, proxying the API to the server on :8080 when VITE_API_URL is set
ui:
    cd ui && pnpm install && pnpm dev

# run the server and the admin UI together, signed in through the local issuer; Ctrl-C stops both
dev:
    #!/usr/bin/env bash
    set -euo pipefail
    trap 'kill $(jobs -p) 2>/dev/null' EXIT
    LATCHKEY_SERVER_ADDR="127.0.0.1:${LATCHKEY_SERVER_PORT:-8080}" just serve &
    until curl -sf "http://127.0.0.1:${LATCHKEY_SERVER_PORT:-8080}/readyz" > /dev/null 2>&1; do sleep 0.5; done
    API_PROXY_TARGET="http://127.0.0.1:${LATCHKEY_SERVER_PORT:-8080}" just ui-live

# run the admin UI against `just serve` instead of the mock, signing in through the local issuer
ui-live:
    cd ui && pnpm install && VITE_API_URL= \
      VITE_LATCHKEY_OIDC_ISSUER="http://localhost:${LATCHKEY_ISSUER_PORT:-8089}/users" \
      VITE_LATCHKEY_OIDC_CLIENT_ID=latchkey-ui VITE_LATCHKEY_OIDC_TENANT_CLAIM=tenant pnpm dev

# generate the UI's TypeScript protobuf messages and service descriptors
ui-gen:
    cd ui && pnpm install && pnpm codegen

# build the admin UI into ui/build, which `just build` and `just binaries` embed with -tags embedui
ui-build:
    cd ui && pnpm install && pnpm build

# build the server with the admin UI embedded into bin/server
build: ui-build
    go build -tags embedui -o bin/server ./cmd/server

# build the Linux binary the container image ships, the server with the admin UI embedded (`arch`: amd64 or arm64, default this machine's)
binaries arch=`go env GOARCH`: ui-build
    CGO_ENABLED=0 GOOS=linux GOARCH={{ arch }} go build -tags embedui -trimpath -ldflags='-s -w' -o bin/latchkey/server ./cmd/server

# build the server image for `arch` as galaxy-io/latchkey/server:latest (CONTAINER_ENGINE=podman for Podman)
images arch=`go env GOARCH`: (binaries arch)
    "${CONTAINER_ENGINE:-docker}" build --platform linux/{{ arch }} -f cmd/server/Dockerfile -t galaxy-io/latchkey/server:latest .

# run every UI gate: types, lint, format, both builds, the package checks, and the committed generated code
ui-check:
    #!/usr/bin/env bash
    set -euo pipefail
    cd ui
    pnpm install --frozen-lockfile
    pnpm codegen
    pnpm check
    changes="$(git status --porcelain -- src/gen src/host/routeTree.gen.ts)"
    if [ -n "$changes" ]; then echo "generated UI code is out of date:"; echo "$changes"; exit 1; fi

# Biome format for the UI package
ui-format mode="fix":
    cd ui && pnpm run {{ if mode == "check" { "format:check" } else { "format" } }}

# Biome lint for the UI package
ui-lint mode="fix":
    cd ui && pnpm run {{ if mode == "check" { "lint:check" } else { "lint" } }}

# serve the docs site locally
docs:
    cd docs && pnpm install && pnpm dev
