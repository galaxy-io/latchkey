# Contributing to Latchkey

Thanks for helping improve Latchkey. This guide explains how to set up the project, make a change, and open a pull request.

## Before you start

For a bug fix, open or link an issue that explains what happened and what you expected. For a large feature or architectural change, open a feature request before you start. This gives us time to agree on the approach.

By participating, you agree to follow our [Code of Conduct](../CODE_OF_CONDUCT.md).

Do not include credentials, customer data, production connection strings, tokens, or other secrets in issues, tests, fixtures, logs, or commits.

## Development setup

You will need:

- Go 1.26.4 or newer
- Docker with Compose
- `just`
- Node.js 22 and pnpm 12 for the admin UI and the docs
- `golangci-lint`, Buf, `protoc-gen-go` and `protoc-gen-connect-go` for formatting, linting, and code generation
- Helm, mikefarah `yq` and `helm-docs` to check the Helm chart

On macOS, the repository's [`Brewfile`](../Brewfile) installs Go, `just`, Buf, `golangci-lint`, `jq`, Node.js, pnpm and Docker:

```sh
brew bundle
```

Install the rest with your package manager. Then list the available tasks:

```sh
just --list
```

Start PostgreSQL and a local token issuer, then run the server and the admin UI together:

```sh
just infra
just dev
```

Open <http://localhost:5175> to use the admin UI. `just serve` runs the server alone on SQLite, and `just token <service>` prints a token to call it with. When you finish, run `just infra down`. Run `just infra down volumes` if you also want to delete local data.

## Making a change

1. Fork the repository and clone your fork.
2. Create a focused branch from the latest `main`.
3. Add or update tests for behavior changes.
4. Regenerate checked-in artifacts when their sources change.
5. Run the relevant formatting, lint, build, and test commands.
6. Open a pull request to the upstream repository. Explain the problem, your approach, and how you tested the change.

Keep each pull request focused on one concern. Clearly note changes to the protobuf API or its annotations, the call rules in `server/rules.go`, datastore migrations, configuration, or Helm values.

Latchkey fails closed. Errors, timeouts and missing annotations deny. A change to a check or a call rule needs a test for each caller it allows and each it refuses.

## Code generation

We commit generated API, datastore and UI client code. Do not edit it by hand.

| Changed source | Command | Generated output |
| --- | --- | --- |
| `protos/**/*.proto` | `just proto` | Go and ConnectRPC stubs in `api/` |
| `protos/**/*.proto` | `just ui-gen` | TypeScript messages in `ui/src/gen/` |
| `datastore/{postgres,sqlite}/queries/*.sql`, `migrations/` or `sqlc.yaml` | `just sqlc` | Query code in `sqlcgen/` |
| Any of the above | `just gen` | All generated code |
| `charts/latchkey/values.yaml` | `just chart-docs` | The chart's `README.md` |

Use `just proto-check` and `just sqlc-check` to confirm generated files are current. A new service also needs a rule for each RPC in `server/rules.go` and a proxy entry in `ui/vite.config.ts`.

## Tests and checks

Run the checks that apply to your change. Start with:

```sh
just format check
just lint check
just test
```

Useful targeted commands include:

```sh
just test-integration   # PostgreSQL tests, started with Testcontainers
just ui-check           # Type-check, lint and build the admin UI
just proto-lint         # Lint protobuf definitions
just chart-check        # Render the Helm chart and check its security notes
```

`just test` runs the unit tests, which need no Docker or PostgreSQL. `just test-integration` runs the tests in the `tests` module and needs Docker. A change to the datastore should pass both, since every store behavior runs against SQLite and PostgreSQL.

For a small change, you may run the narrowest relevant package or test. List the exact commands in your pull request.

## Docs changes

The documentation site lives in [`docs/`](../docs) and is built with Mintlify. Run it with `just docs`, and run `pnpm validate` and `pnpm check` from `docs/` before opening a pull request. Check every claim against the code.

## Pull requests

Pull request titles follow [Conventional Commits](https://www.conventionalcommits.org), such as `fix(server): refuse an unprovisioned tenant`. CI enforces this, and release-please uses the titles to version releases.

A pull request should include:

- A short description of the problem and why the change is needed
- The approach and any important tradeoffs
- Links to related issues
- Screenshots or recordings for admin UI changes
- Compatibility notes for API, configuration, or schema changes
- The commands used to test the change

Before requesting review, confirm that:

- Generated files are current
- Formatting, linting, and relevant tests pass
- Tests cover new behavior
- Documentation and examples are current
- The change contains no secrets or unrelated generated files

Rules in [`.github/CODEOWNERS`](CODEOWNERS) request the right reviewers automatically.

## Reporting bugs and proposing features

Use GitHub Issues for bugs and feature proposals. Search first to avoid duplicates. Include the use case, affected component, environment, and constraints. Remove all sensitive information.

Do not open a public issue for a security report. Follow the [security policy](../SECURITY.md) instead.
