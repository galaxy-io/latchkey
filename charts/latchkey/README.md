# Latchkey Helm Chart

This chart deploys the Latchkey server in service mode, with the admin UI embedded, and the configuration that connects it to PostgreSQL and the identity providers.

- **server** is a Deployment behind one Service, sized by `server.replicas` or, with `server.autoscaling.enabled`, by a HorizontalPodAutoscaler on CPU. Any replica answers any check from its own in-memory snapshot, so readiness does not depend on the database. The server connects as `latchkey_app` and refuses to start if the schema is behind the version it expects.
- **migrate** is a Job that runs `server -migrate` as `latchkey_owner` before every install and upgrade.

The chart runs Latchkey on PostgreSQL only. SQLite is for a single process, such as a product that embeds Latchkey.

## Database

Latchkey keeps its tables in its own `latchkey` schema behind its own roles. Runtime code never holds DDL rights. Create the schema and roles once per database with `datastore/postgres/install.sql`, as a superuser or a role with `CREATEROLE`.

```sh
psql "$ADMIN_DSN" -v owner_pw="$OWNER_PASSWORD" -v app_pw="$APP_PASSWORD" -f datastore/postgres/install.sql
```

That leaves two login roles the chart needs.

| Role | Used by | Chart value |
|---|---|---|
| `latchkey_owner` | The migration Job | `persistence.postgresql.ownerDsn` or `existingMigrateSecret` |
| `latchkey_app` | The server | `persistence.postgresql.dsn` or `existingSecret` |

The chart does not vendor PostgreSQL. A vendored database would still need `install.sql` run against it, and the roles are a boundary the installer owns.

## Migrations

With `persistence.migrate` on, the default, a Helm `pre-install` and `pre-upgrade` hook runs `server -migrate` with the server image and exits. Helm waits for it before it touches the Deployment, so new replicas never start against an old schema. A PostgreSQL advisory lock keeps two runners from racing. Every migration stays compatible with the previous release, so old replicas keep serving while the new ones roll out, and `helm rollback` works.

The Job runs before anything else in the release, so the owner credentials reach it through a Secret of their own. With `persistence.postgresql.ownerDsn`, the chart creates that Secret as a hook too and deletes it once the migration succeeds, so the cluster holds owner credentials only while migrations run. With `existingMigrateSecret`, create that Secret before installing and manage it yourself.

Set `persistence.migrate=false` to run migrations some other way, such as `server -migrate` from a pipeline with owner credentials, before each upgrade.

## Installing

The image goes to `ghcr.io/galaxy-io/latchkey/server` and the chart to `oci://ghcr.io/galaxy-io/charts/latchkey`, and only when `.github/workflows/images.yaml` and `.github/workflows/chart.yaml` are run with `publish` on. Nothing publishes on a push or a pull request. The examples below install from a checkout. To install a published chart, use the OCI reference in place of `charts/latchkey`.

Supply both connection strings through existing Secrets.

```sh
kubectl create secret generic latchkey-runtime \
  --from-literal=LATCHKEY_POSTGRES_DSN='postgresql://latchkey_app:PASSWORD@HOST:5432/latchkey?sslmode=require'
kubectl create secret generic latchkey-owner \
  --from-literal=LATCHKEY_POSTGRES_DSN='postgresql://latchkey_owner:PASSWORD@HOST:5432/latchkey?sslmode=require'

helm upgrade --install latchkey charts/latchkey \
  --set existingSecret=latchkey-runtime \
  --set existingMigrateSecret=latchkey-owner \
  --set identity.serviceIssuer=https://kubernetes.default.svc \
  --set authority.domains.filament=service:system:serviceaccount:default:filament
```

Or let the chart create both Secrets.

```sh
helm upgrade --install latchkey charts/latchkey \
  --set-string persistence.postgresql.dsn='postgresql://latchkey_app:PASSWORD@HOST:5432/latchkey?sslmode=require' \
  --set-string persistence.postgresql.ownerDsn='postgresql://latchkey_owner:PASSWORD@HOST:5432/latchkey?sslmode=require' \
  --set identity.serviceIssuer=https://kubernetes.default.svc
```

## Runtime configuration

The chart renders every variable the server reads into a ConfigMap and puts the connection string in a Secret. `docs/pages/guides/deployment/configuration.mdx` lists each variable with the chart value that sets it, and every value is documented in [values.yaml](values.yaml).

The server needs at least one issuer. `identity.serviceIssuer` trusts product and Management tokens, the cluster's OIDC issuer in Kubernetes. `identity.oidc.issuer` trusts the users' identity provider and needs `identity.oidc.tenantClaim`. `authority.domains` is the only source of domain owners, so moving a domain is a change to it and an upgrade.

Set `bootstrap.tenant` and `bootstrap.admin` together to provision the first tenant and bind its first Admin when the tenant is created. Set `ui.oidcClientId` to turn on the admin UI's sign-in.

## Images

`cmd/server/Dockerfile` builds the server on distroless, from the binary `just binaries` builds with the admin UI embedded. `just images` builds it for this machine's architecture.
