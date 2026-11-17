# Latchkey

Latchkey is plug-and-play authorization for ConnectRPC services.

Before any product RPC reaches its handler, Latchkey answers one question. May this subject perform this action on this kind of resource, and on this specific resource? Products describe their domain in proto annotations, and Latchkey evaluates a fixed model of roles, groups and bindings and returns allow or deny.

Run Latchkey as a service that several products share, or embed it in a single Go product with nothing extra to deploy.

> Latchkey is private and pre-V1. The design is written and the code is underway.

## Getting started

To work on Latchkey locally, install Go, Docker, `just`, buf and Node.js. On macOS, the repository's `Brewfile` installs the toolchain:

```sh
brew bundle
```

Start PostgreSQL and a local token issuer, and read the docs site locally:

```sh
just infra
just docs
```

Run the server and call it as a product would. `just serve` uses SQLite and makes `service:filament` the owner of the `filament` domain and `service:operator` an operator. `just token` prints a token for either:

```sh
just serve

# in another terminal
buf curl --schema . --protocol connect \
  -H "Authorization: Bearer $(just token filament)" \
  -d '{"domain": "filament", "version": "0.1.0", "kinds": [{"name": "filament.pipeline", "actions": ["ACTION_READ", "ACTION_UPDATE"], "resource_scoped": true}]}' \
  http://localhost:8080/latchkey.v1.DomainService/RegisterDomain
```

## Integrating a product

A product annotates its protos with the kinds it owns and the permission each RPC needs, then installs one Connect interceptor:

```proto
rpc GetPipeline(GetPipelineRequest) returns (GetPipelineResponse) {
  option (latchkey.v1.requires) = {action: ACTION_READ};
}
```

The annotations drive both what the product registers and what the interceptor enforces, so the two cannot drift. See [Integrating a product](docs/pages/guides/usage/integrating.mdx).

## Deploying Latchkey

In service mode Latchkey is a Go binary over a single Postgres 15 or later database, with two replicas per tenant in Galaxy Cloud. In embedded mode it runs inside the product. Its tables always live in their own schema behind their own roles. See [Deploying Latchkey](docs/pages/guides/deployment/overview.mdx).

## How it works

Each replica answers every check from an in-memory snapshot of the tenant's kinds, roles, bindings, subjects and groups, and Postgres holds the truth. Every write that can change a decision bumps the tenant's access revision in the same transaction and reaches every replica through a Postgres `NOTIFY`. Callers that need to read their own writes pass the revision back. Errors, timeouts and an unreachable service all deny. See [Concepts](docs/pages/guides/concepts/overview.mdx) and [Architecture](docs/pages/guides/concepts/architecture.mdx).

## Developing Latchkey

Latchkey is written in Go, with a React and TypeScript admin UI. The API lives in [`protos/latchkey/v1`](protos/latchkey/v1), the schema in [`datastore/`](datastore), and the docs site in [`docs/`](docs). [`AGENTS.md`](AGENTS.md) says where everything lives.

## Community

- Report bugs or propose features through [GitHub Issues](https://github.com/galaxy-io/latchkey/issues).
