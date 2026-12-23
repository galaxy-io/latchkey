# Latchkey UI

Admin UI for Latchkey, built with Vite + React + [@galaxy-io/dls](https://www.npmjs.com/package/@galaxy-io/dls) (the Galaxy Design Language System), talking to the ConnectRPC services in `protos/latchkey/v1`.

## Develop

```bash
just infra   # postgres + the local token issuer
just dev     # server (:8080) + this UI (:5175)
```

Or run the pieces individually: `just serve` and `just ui`. Sign in as `admin`, the `acme` tenant's first Admin.

The dev server proxies every `latchkey.v1` service to `http://localhost:8080` (the port `just serve` binds), so the app is same-origin in dev and prod alike. Set `API_PROXY_TARGET` to proxy to another local server, or `VITE_API_URL` to point the app at a remote Latchkey instance. In dev, Vite writes the runtime config the server writes in production, so the UI signs in through the local issuer with the authorization code flow and PKCE and keeps the token in memory only. The `LATCHKEY_OIDC_*` and `LATCHKEY_UI_OIDC_CLIENT_ID` variables `just serve` reads override it.

## Build & embed

The server binary embeds this app. `just build` builds `build/` and compiles `cmd/server` with `-tags embedui`. To build those pieces from the repository root:

```bash
just ui-build                                       # tsc + vite build → ui/build/
go build -tags embedui -o bin/server ./cmd/server   # binary serving API + UI
```

Without `-tags embedui`, `ui.Handler()` serves a placeholder page and `go build ./...` needs no Node toolchain.

## Module and host

The same `src/` tree also builds `@galaxy-io/latchkey-ui`, a module a Galaxy host mounts under any path. Release Please tags each release `latchkey-ui-<version>`, and the tag publishes it to npm.

```bash
pnpm build:lib       # vite.lib.config.ts → dist/
pnpm check:package   # publint and the dist import scan
pnpm check:host      # type-check and build the fixture host against the package
```

`src/host/` is standalone-only and never ships. `src/module/` is the module's surface. The public API is the `exports` map in `package.json`.

| Subpath | What |
|---|---|
| `./paths` | `LatchkeyPath`, `createLatchkeyHref`, `Flow` and `createLatchkeyFlowSearch` |
| `./routes` | one `*RouteOptions` per page, plus `latchkeyLayoutRouteOptions` and `latchkeyNotFoundRouteOptions` |
| `./LatchkeyLayout` | the shell, its sidebar and the URL-driven drawers and modals |
| `./commands` | `useLatchkeyCommandItems({ tenant, base, transport })` for a host command palette |
| `./pages/<Page>` | `AccessPage`, `MembersPage`, `GroupsPage`, `BindingsPage`, `RolesPage`, `KindsPage`, `AuditPage`, `NotFoundPage` |
| `./styles.css` | every class the module renders, all prefixed `latchkey-` |

`fixtures/host/` is the reference host and the executable copy of this contract. A host does the following.

1. **Install** `@galaxy-io/latchkey-ui` from npm (`pnpm add @galaxy-io/latchkey-ui`) and every peer dependency in `package.json`. The host `tsconfig` uses `"moduleResolution": "bundler"`, and the host bundler replaces `process.env.NODE_ENV`.
2. **Import the CSS once** at the app entry, in this order. `@galaxy-io/dls/styles.css`, `tokens.css`, `fonts.css`, then `@galaxy-io/latchkey-ui/styles.css`.
3. **Mount the providers** above the router. `GalaxyProvider` owns the theme, then `QueryClientProvider` and `RouterProvider`.
4. **Give Latchkey a transport.** Latchkey reads the connect-query transport from context. Nest a `TransportProvider` in the layout route's component when the host's global transport does not reach Latchkey's services, and pass the same instance to `useLatchkeyCommandItems` when the palette lives outside the mount.
5. **Mount the layout.** Render `LatchkeyLayout` with the required `tenant` prop, the tenant the host's workspace maps to. Every request names it. Pass `sidebarFooter` to add host entries above the module's own footer, such as an account menu.
6. **Add the routes.**
   - A layout route `{ ...latchkeyLayoutRouteOptions, component: Layout }`.
   - One child per page, `{ ...rolesRouteOptions, component: RolesPage }`.
   - A `$` splat `{ ...latchkeyNotFoundRouteOptions, component: NotFoundPage }`.
   - The `/` → `access` redirect as a host file with an absolute path.
   - No `defaultPendingComponent`, `defaultErrorComponent` or `defaultNotFoundComponent` is needed. The route options carry Latchkey's own.
7. **Add the commands.** Spread `useLatchkeyCommandItems({ tenant, base, transport })` into the host's command palette. `base` is the mount path, used when the palette renders outside the mount.
8. **Own the query client.** Skip retries for `NotFound`, `PermissionDenied`, `Unauthenticated`, `InvalidArgument` and `Unimplemented`. A `staleTime` of 30s is recommended.
9. **Proxy** every `latchkey.v1` service in `vite.config.ts` to the Latchkey API at the transport's `baseUrl`.
10. **Give the layout a box.** `LatchkeyLayout` fills its parent, so the parent needs a definite height (a flex child with `min-height: 0`).

### Releasing

`@galaxy-io/latchkey-ui` is published to npm by `.github/workflows/ui-release.yaml`. The `latchkey-ui` release-please component bumps `package.json` from conventional commits under `ui/`. Merging its release PR tags `latchkey-ui-x.y.z`, and the workflow then runs `just ui-check` and publishes through npm trusted publishing, with no token.

## Codegen

TypeScript clients are generated from `../protos` into `src/gen/` (checked in):

```bash
cd ui && pnpm codegen   # buf generate
```

Re-run after changing the protos, or run `just ui-gen` from the root. `src/host/routeTree.gen.ts` is generated by the TanStack Router plugin during `pnpm dev` / `pnpm build` and is also checked in.

## Gates

`pnpm check` runs every gate. It covers types, lint, format, both builds, the package checks and the fixture host. From the root, `just ui-check` runs it and fails on stale `src/gen` or `src/host/routeTree.gen.ts`, as CI does.

## Conventions

Everything in `src/` follows the `latchkey-ui` skill at `.agents/skills/latchkey-ui`, loaded with the org's `galaxy-ui` skill. Read its `SKILL.md` before adding a screen.
