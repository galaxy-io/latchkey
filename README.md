<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/latchkey-dark.svg">
  <source media="(prefers-color-scheme: light)" srcset=".github/assets/latchkey-light.svg">
  <img alt="Latchkey: plug-and-play authorization for ConnectRPC services" src=".github/assets/latchkey-light.svg" width="520">
</picture>

[![Release](https://img.shields.io/github/v/release/galaxy-io/latchkey?filter=v*)](https://github.com/galaxy-io/latchkey/releases)
[![Tests](https://github.com/galaxy-io/latchkey/actions/workflows/test.yaml/badge.svg)](https://github.com/galaxy-io/latchkey/actions/workflows/test.yaml)
[![License: Apache 2.0](https://img.shields.io/badge/License-Apache_2.0-blue.svg)](LICENSE)
[![Ask DeepWiki](https://img.shields.io/badge/DeepWiki-Ask-7B3FE4)](https://deepwiki.com/galaxy-io/latchkey)
[![Slack](https://img.shields.io/badge/slack-join-4A154B?logo=slack&logoColor=white)](https://join.slack.com/t/galaxy-io-community/shared_invite/zt-45qln0zg5-9CTvKVXugvh3sEhpD6KzJQ)

</div>

# Latchkey

Latchkey is plug-and-play authorization for ConnectRPC services.

Before any product RPC reaches its handler, Latchkey answers one question. May this subject perform this action on this kind of resource, and on this specific resource? Products describe their domain in proto annotations, and Latchkey evaluates a fixed model of roles, groups and bindings and returns allow or deny.

Run Latchkey as a service that several products share, or embed it in a single Go product with nothing extra to deploy.

> [!WARNING]
> Latchkey is in early development. APIs, the Helm chart and the database schema may change between releases before v1.0.0, so pin a version and read the release notes before you upgrade.

## Install

Install the Helm chart from GitHub Container Registry:

```sh
helm upgrade --install latchkey oci://ghcr.io/galaxy-io/charts/latchkey \
  --set existingSecret=latchkey-db \
  --set identity.serviceIssuer=https://oidc.eks.us-east-1.amazonaws.com/id/EXAMPLE \
  --set identity.oidc.audience=latchkey
```

See [Deploying Latchkey](https://latchkey.getgalaxy.io/pages/guides/deployment/overview) for the image, the database setup and the other ways to run it.

Install the `latchkey` CLI on macOS via Homebrew:

```sh
brew install --cask galaxy-io/tap/latchkey
```

Prebuilt binaries for Linux and macOS are on the [releases page](https://github.com/galaxy-io/latchkey/releases).

## Getting started

To work on Latchkey locally, install Go, Docker, `just`, Buf, jq, Node.js and pnpm. On macOS, the repository's `Brewfile` installs them:

```sh
brew bundle
```

Start PostgreSQL and a local token issuer, then run the server and the admin UI together:

```sh
just infra
just dev
```

Open <http://localhost:5175> and sign in as `admin`, the `acme` tenant's first Admin. The server runs on SQLite and makes `service:filament` the owner of the `filament` domain and `service:operator` an operator. Call it as a product would, with a token from `just token` for either:

```sh
buf curl --schema . --protocol connect \
  -H "Authorization: Bearer $(just token filament)" \
  -d '{"domain": "filament", "version": "0.1.0", "kinds": [{"name": "filament.pipeline", "actions": ["ACTION_READ", "ACTION_UPDATE"], "resource_scoped": true}]}' \
  http://localhost:8080/latchkey.v1.DomainService/RegisterDomain
```

When you are finished, stop the local infrastructure with:

```sh
just infra down
```

## Integrating a product

A product annotates its protos with the kinds it owns and the permission each RPC needs, then installs one Connect interceptor:

```proto
rpc GetPipeline(GetPipelineRequest) returns (GetPipelineResponse) {
  option (latchkey.v1.requires) = {action: ACTION_READ};
}
```

The annotations drive both what the product registers and what the interceptor enforces, so the two cannot drift. See [Integrating a product](https://latchkey.getgalaxy.io/pages/guides/usage/integrating).

## Deploying Latchkey

In service mode Latchkey is a Go binary over a single Postgres 15 or later database, with two replicas per tenant in Galaxy Cloud. In embedded mode it runs inside the product. Its tables always live in their own schema behind their own roles. See [Deploying Latchkey](https://latchkey.getgalaxy.io/pages/guides/deployment/overview) and the [Helm chart README](charts/latchkey/README.md).

## How it works

Each replica answers every check from an in-memory snapshot of the tenant's kinds, roles, bindings, subjects and groups, and Postgres holds the truth. Every write that can change a decision bumps the tenant's access revision in the same transaction and reaches every replica through a Postgres `NOTIFY`. Callers that need to read their own writes pass the revision back. Errors, timeouts and an unreachable service all deny. See [Concepts](https://latchkey.getgalaxy.io/pages/guides/concepts/overview) and [Architecture](https://latchkey.getgalaxy.io/pages/guides/concepts/architecture).

## Developing Latchkey

Latchkey is written in Go, with a React and TypeScript admin UI. The API lives in [`protos/latchkey/v1`](protos/latchkey/v1), the schema in [`datastore/`](datastore), and the docs site in [`docs/`](docs). [`AGENTS.md`](AGENTS.md) says where everything lives. Contributions to the server, the SDK, the admin UI, deployment tooling, tests and documentation are welcome.

See [CONTRIBUTING.md](.github/CONTRIBUTING.md) for repository setup, code generation, tests, and pull request guidance.

## Community

- Read the [Latchkey documentation](https://latchkey.getgalaxy.io).
- Ask questions and meet other users in the [Galaxy Slack community](https://join.slack.com/t/galaxy-io-community/shared_invite/zt-45qln0zg5-9CTvKVXugvh3sEhpD6KzJQ).
- Report bugs or propose features through [GitHub Issues](https://github.com/galaxy-io/latchkey/issues).
