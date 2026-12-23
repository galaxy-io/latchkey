# Latchkey: agent guide

Latchkey is plug-and-play authorization for ConnectRPC services, run as a service or embedded in a Go product. It has a protobuf API (`protos/`, `api/`), Postgres and SQLite datastores (`datastore/`), the Go server and CLI (`server/`, `cmd/server`, `cmd/latchkey`) and a Mintlify docs site (`docs/`). The server serves `DomainService`, `TenantService`, `AuthorizationService`, `AuditService`, `DirectoryService` and the management API (`RoleService`, `BindingService`, `GroupService` and `SubjectService`), and serves the React admin UI from `ui/`. The SDK, the root package `latchkey`, has registration and enforcement in shadow, remote and embedded mode. `embedded` runs Latchkey inside a product, and `latchkeytest` tests a product against real Latchkey. This file says where the house conventions live so you do not re-derive them. They follow Alchemy and Filament, so the repositories feel the same.

## Skills

The repository ships its conventions as skills under `.agents/skills/` (`.claude` is a symlink to `.agents`, so Claude Code loads them automatically). `latchkey-ui` covers `ui/`, shaped like `alchemy-ui` and `filament-ui`.

## UI

Work in `ui/` follows the `latchkey-ui` skill, loaded with the org's `galaxy-ui` skill for the Galaxy app architecture and the design system.

- React 18, Vite, TanStack Router, ConnectRPC through `@connectrpc/connect-query`, Linaria and `@galaxy-io/dls`, the Galaxy app stack.
- The UI is the minimum an Admin needs (`docs/pages/manage/web.mdx`). It holds no authorization logic. Validation and guards come back from the server as errors.
- The server embeds `ui/build` when built with `-tags embedui`, so `go build ./...` needs no Node. The Go package in `ui/` mirrors Alchemy's: the embed and its placeholder stub, the SPA fallback, and the runtime config written into `index.html`. It also sets the Content Security Policy.

## Services

There are two binaries under `cmd/`, sharing wiring in `cmd/internal/`. `cmd` is its own Go module, so what only the binaries need (cobra, the OTLP exporters) stays out of the module products import. It and the root form a workspace (`go.work`). `tests` is a third module and stays out of the workspace, so `go work sync` never raises the root's versions to what Testcontainers needs. Build one module with `GOWORK=off go build ./...` inside it (`tests` needs `-tags integration`), and use `just lint` and `just tidy`, which run in each.

- `cmd/server` serves the ConnectRPC API and the embedded admin UI. `-migrate` applies datastore migrations and exits. `LATCHKEY_BOOTSTRAP_TENANT` with `LATCHKEY_BOOTSTRAP_ADMIN` or `LATCHKEY_BOOTSTRAP_GROUPS` provisions the first tenant, and binds its first Admin and its starting groups when the tenant is created. Who may call each RPC is one table, `rules` in `server/rules.go`. An RPC with no entry is denied, and a test fails for any served RPC that lacks one.
- `cmd/latchkey` is the CLI, a thin client of the management API plus operator commands such as `export` (`docs/pages/manage/cli.mdx`). It is built on cobra, with a `cliApp` holding the writers, `rootCommand` in `root.go` and one file per command. Its contexts, credential store and table style are in `cmd/internal/cli`.

Embedded mode is the same Go packages called in process by a product. `embedded` calls the server's handlers through `server.Local`, which applies each RPC's rule as `Mount` does and skips authentication and the request size limit, which only matter on the wire.

## SDK

The SDK is the module's root package, `latchkey`, so products write `latchkey.NewRegistration`. Products import it along with the generated extension descriptors in `api/`. Its dependencies outside the standard library are limited to `api/`, Connect, protobuf, `golang.org/x/mod`, `golang.org/x/sync` and the OpenTelemetry API, and `TestImportsStayLight` in `imports_test.go` fails on anything else. The dependency points one way: the root package never imports the server, engine or datastore packages, and they may import it, as `embedded` does, so no import cycle can form. A package every product imports goes in `sdkPackages` in that test, and every other top-level directory is listed in `otherPackages`, so a package in neither fails. `embedded` and `latchkeytest` run Latchkey itself, so they are in `otherPackages`, and only a product that embeds Latchkey or tests against it takes on what they import. Widen the allowed list only on purpose. Products share the module's `go.mod`. If they ever need the SDK without the server's requirements, the server side moves into a nested module, not the SDK.

## API and datastore

- Protos are `protos/latchkey/v1`, one file per concern plus `service.proto` for the services Latchkey serves, `options.proto` for the annotations products put on their own protos and `calls.proto` for `CallCheckService`, which products serve through the SDK. `just proto` regenerates `api/` and `just proto-check` verifies it. Every RPC takes an `XxxRequest` and returns an `XxxResponse`, and List calls use the shared `PaginationRequest` and `PaginationResponse`.
- Every management write returns the tenant's new access revision. Every write that can change a decision bumps it in the same transaction, appends to the audit log and sends `NOTIFY latchkey`. Keep that true in every new write path.
- Migrations are goose files under `datastore/{postgres,sqlite}/migrations`. Until the first release, schema changes go into `00001` itself, since no database needs upgrading yet. A local database from before such a change keeps its old schema and fails at startup, so delete `.local/latchkey.db` and run `just infra down volumes` after one. After it, never edit a shipped migration. Append a new numbered file, and keep every Postgres migration compatible with the previous release (expand now, contract one release later). Keep the SQLite schema in step with Postgres.
- The database boundary is load-bearing. `datastore/postgres/install.sql` creates the roles and the schema, and `postgres.Migrate` grants the rest as `latchkey_owner` at the start of every run. Runtime code connects as `latchkey_app` and never holds DDL rights. Anything the runtime needs beyond plain reads and writes is a narrow `SECURITY DEFINER` function owned by `latchkey_owner`, with `EXECUTE` revoked from `PUBLIC` and granted to one role.
- Anything that needs Postgres is an integration test behind the `integration` build tag, provisioned in code with Testcontainers. Integration tests live in the `tests` module (`tests/integration/postgres`), so Testcontainers and its Docker dependencies stay out of the root `go.mod`. They use only what the packages export, plus SQL over their own connections. `just test` runs the unit tests and `just test-integration` runs the integration tests.
- Fail closed. Errors, timeouts and missing annotations deny. Never add a code path that allows on failure.

## Releases

Release Please keeps a release PR open from the Conventional Commits on `main` (`release-please-config.json`). Merging it tags `vX.Y.Z`, and the tag runs `.github/workflows/release.yaml`, which publishes the server image to `ghcr.io/galaxy-io/latchkey/server` (`images.yaml`, `cmd/server/Dockerfile`) and the `latchkey` CLI as release binaries and a Homebrew cask (`cli.yaml`, `.goreleaser.yaml`). The version is stamped into `version.Version` at build time and shows in `latchkey version`, the server's `/version` and its metrics. `just image` builds the same image locally. The Helm chart in `charts/latchkey` is published with each release to `oci://ghcr.io/galaxy-io/charts/latchkey` (`chart.yaml`), versioned with the app, and `just chart-check` renders it and checks its security notes. Each release also pushes the protos to `buf.build/galaxy-io/latchkey` (the `protos` job in `release.yaml`), which is where products get `latchkey/v1/options.proto`. Once all of that is published, the `announce` job posts the release notes to the Galaxy community Slack through the `SLACK_COMMUNITY_WEBHOOK_URL` repository secret.

`@galaxy-io/latchkey-ui` ships to npm through its own Release Please component, `latchkey-ui`. Its release tags `latchkey-ui-x.y.z`, and the tag runs `.github/workflows/ui-release.yaml`, which runs `just ui-check` and publishes through npm trusted publishing, with no token.

## Runtime configuration

Configuration is explicit environment variables, one per value, prefixed `LATCHKEY_`. The exception is a variable the Galaxy products already share, which keeps its shared name. `GALAXY_<PRODUCT>_URL` says where each product's UI is served and is read through `ui.ProductURLsFromEnv`, as in Alchemy and Filament. Where those two already agree on a convention, match it exactly rather than inventing a Latchkey one. Do not add a config file format. `cmd/server/config.go` is the only place the server reads them, apart from the standard `OTEL_*` variables, which `cmd/internal/otel` reads: `Load` parses every variable into one `Config` and reports every problem at once. `docs/pages/deploy/configuration.mdx` is the user-facing list and must change with `config.go`, and so must the chart's `values.yaml` and `templates/configmap.yaml`. `LATCHKEY_DOMAINS` is the only source of domain owners.

## Repository

- `just` is the task runner. `just --list` shows every recipe. `just gen` regenerates all checked-in generated code, `just infra` starts Postgres and a local token issuer, `just serve` runs the server against that issuer on SQLite, `just token <service>` prints a token for it, `just ui` runs the admin UI against `just serve` with a real sign-in, `just dev` runs the two together, `just build` builds the server with the UI embedded, and `just docs` serves the docs site.
- Docs are a Mintlify site under `docs/`. Prose in docs avoids semicolons and colons and keeps sentences tight. Each topic has one page. Change it there and link to it rather than restating it. The pages under `docs/pages/reference/api/` are generated from the proto comments. After changing a proto, run `python3 scripts/gen-api-reference.py` in `docs/` and never edit those pages by hand. After adding a diagram, callout or facts block to a page, run `python3 scripts/agentify.py` on it so agents get a Markdown form.
- `design/` holds local design notes, including the decision record. It is ignored by git, so never commit it or link to it from tracked files.
- Products integrate only through annotations and the SDK, and Latchkey's UI never goes into a product's UI.
- Do not commit, push or open pull requests unless asked. Leave edits in the working tree and report what changed.
