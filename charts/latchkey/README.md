# Latchkey Helm Chart

![Chart](https://img.shields.io/github/v/tag/galaxy-io/latchkey?filter=helm-chart-*&label=chart)
![App](https://img.shields.io/github/v/tag/galaxy-io/latchkey?filter=v*&sort=semver&label=app)

A Helm chart for the Latchkey authorization server

## Introduction

This chart runs the Latchkey server in service mode: a Deployment that serves
the API and the admin UI, a migration Job that runs before every install and
upgrade, and the Service, ServiceAccount and optional Ingress, NetworkPolicy
and PodDisruptionBudget around it. It needs a PostgreSQL database, your own
or, for local and test clusters, the vendored Bitnami chart.

## Optional Requirements

| Repository | Name | Version |
|------------|------|---------|
| https://charts.bitnami.com/bitnami | postgresql | 18.7.11 |

The vendored PostgreSQL chart is disabled by default. See the [Bitnami PostgreSQL chart](https://artifacthub.io/packages/helm/bitnami/postgresql) documentation for its full configuration surface.

## Before the first install

Create Latchkey's three roles and its `latchkey` schema once, with
`datastore/postgres/install.sql` from the release you install or with your
own tooling. The
[deployment guide](https://latchkey.getgalaxy.io/pages/deploy/database)
lists exactly what each needs. The migration Job connects as
`latchkey_owner`, and the server runs as `latchkey_app`. The vendored
PostgreSQL does this for you.

## Credentials

The server and the migration Job connect as different roles:

- `postgres-dsn` holds the `latchkey_app` connection string. Only the server
  reads it.
- `postgres-owner-dsn` holds the `latchkey_owner` connection string. Only the
  migration Job reads it.

To use an existing Secret:

```sh
kubectl create secret generic latchkey-db \
  --from-literal=postgres-dsn='postgresql://latchkey_app:PASSWORD@HOST:5432/latchkey?sslmode=require' \
  --from-literal=postgres-owner-dsn='postgresql://latchkey_owner:PASSWORD@HOST:5432/latchkey?sslmode=require'

helm upgrade --install latchkey oci://ghcr.io/galaxy-io/charts/latchkey \
  --set existingSecret=latchkey-db \
  --set identity.serviceIssuer=https://oidc.eks.us-east-1.amazonaws.com/id/EXAMPLE \
  --set identity.oidc.audience=latchkey
```

Without `existingSecret`, the chart creates a Secret from `database.dsn`,
and one for `database.ownerDsn` that it deletes once the migration Job
succeeds. Helm keeps the values you pass in its release history, which anyone
who can read Secrets in the namespace can see, so use `existingSecret` in
production.

The server reads `postgres-dsn` when it starts. After rotating it in an
existing Secret, restart the server and wait for the rollout to finish before
revoking the old credential. The Deployment is the one the install notes
name, `latchkey-server` for a release named `latchkey`.

```sh
kubectl rollout restart deployment/latchkey-server
kubectl rollout status deployment/latchkey-server
```

## Vendored PostgreSQL

For a local or test cluster, the chart can run PostgreSQL itself. It then
runs `install.sql` on the database's first boot, builds both connection
strings, and migrates after the install and after every upgrade, since the
database does not exist before the release does. Until the first migration
finishes, the server exits and restarts. Install without `--wait` or
`--atomic`, which hold the migration back until the server is ready. Flux
and Argo CD wait the same way by default.

```sh
PG_PASSWORD="$(openssl rand -hex 24)"
OWNER_PASSWORD="$(openssl rand -hex 24)"
APP_PASSWORD="$(openssl rand -hex 24)"

helm upgrade --install latchkey oci://ghcr.io/galaxy-io/charts/latchkey \
  --set postgresql.enabled=true \
  --set-string postgresql.auth.postgresPassword="$PG_PASSWORD" \
  --set-string database.vendored.ownerPassword="$OWNER_PASSWORD" \
  --set-string database.vendored.appPassword="$APP_PASSWORD" \
  --set identity.serviceIssuer=https://oidc.eks.us-east-1.amazonaws.com/id/EXAMPLE \
  --set identity.oidc.audience=latchkey \
  --timeout 10m
```

Keep the three passwords. The database takes them only on its first boot, so
every later upgrade must pass the same ones. The longer timeout covers the
database's first boot, which the migration waits out. The owner's password
stays in the `latchkey-postgresql-install` Secret, which the database mounts
on every start, and the superuser's in Bitnami's own Secret. The server
still sees neither.

## Network access

`server.networkPolicy` admits traffic to the server only from the peers in
`server.networkPolicy.from`, such as the products that check access, the
directory owner and the ingress controller. It is off by default, and the
chart refuses to render it with no peers. The cluster's network plugin must
enforce NetworkPolicy.

## Values

| Key | Type | Default | Description |
|-----|------|---------|-------------|
| bootstrap.admin | string | `""` | The bootstrap tenant's first Admin, such as `user:derek` (`LATCHKEY_BOOTSTRAP_ADMIN`). |
| bootstrap.groups | object | `{}` | Directory groups the bootstrap tenant starts with, by external id, each with a built-in role, such as `members: creator` (`LATCHKEY_BOOTSTRAP_GROUPS`). Needs `directoryOwner`. |
| bootstrap.tenant | string | `""` | Tenant to provision at startup (`LATCHKEY_BOOTSTRAP_TENANT`). Set it with `bootstrap.admin`, `bootstrap.groups` or both. |
| commonLabels | object | `{}` | Labels added to all Latchkey resources. |
| database.dsn | string | `""` | `latchkey_app` connection string, stored in the chart-created Secret. Required unless `existingSecret` is set. |
| database.migrate | bool | `true` | Run `server -migrate` as a pre-install and pre-upgrade hook Job, or a post-install and post-upgrade one with the vendored PostgreSQL. Create Latchkey's roles and schema once before the first install, with `install.sql` or your own tooling. |
| database.migrateResources | object | `{}` | Resource requests and limits for the migration Job. |
| database.ownerDsn | string | `""` | `latchkey_owner` connection string for migrations. The chart stores it in a Secret it deletes once the migration succeeds, but Helm's release history keeps the value, so use `existingSecret` in production. Required when `database.migrate` is true, unless `existingSecret` is set. |
| database.vendored.appPassword | string | required when `postgresql.enabled=true` | `latchkey_app`'s password in the vendored PostgreSQL. Letters and digits only. |
| database.vendored.ownerPassword | string | required when `postgresql.enabled=true` | `latchkey_owner`'s password in the vendored PostgreSQL. Letters and digits only, such as from `openssl rand -hex 24`. |
| directoryOwner | string | `""` | The only caller `DirectoryService` accepts, such as `service:management` (`LATCHKEY_DIRECTORY_OWNER`). Empty leaves directory sync closed. |
| domains | object | `{}` | Domain name to owner identity, rendered as `LATCHKEY_DOMAINS`, such as `filament: service:system:serviceaccount:t-123:filament`. |
| existingSecret | string | `""` | Existing Secret with `postgres-dsn`, the `latchkey_app` connection string the server reads, and `postgres-owner-dsn`, the `latchkey_owner` connection string only the migration Job reads. Empty creates the Secrets from `database.dsn` and `database.ownerDsn`. |
| fullnameOverride | string | `""` | String to fully override the generated release name. |
| galaxy.productUrls | object | `{"alchemy":"","filament":"","latchkey":""}` | Where each Galaxy product's UI is served, such as `filament: https://filament.example.com` (`GALAXY_<PRODUCT>_URL`). Set the same block on every product. |
| identity.oidc.audience | string | `""` | Audience every token must carry, such as `latchkey` (`LATCHKEY_OIDC_AUDIENCE`). Required. |
| identity.oidc.issuer | string | `""` | The users' identity provider (`LATCHKEY_OIDC_ISSUER`). |
| identity.oidc.serviceRule | string | `""` | A `claim=value` pair that marks an app token from this issuer (`LATCHKEY_OIDC_SERVICE_RULE`). |
| identity.oidc.subjectClaim | string | `""` | Claim that names the subject (`LATCHKEY_OIDC_SUBJECT_CLAIM`). Empty uses `sub`. |
| identity.oidc.tenantClaim | string | `""` | Claim that names the caller's tenant, such as `org_id` (`LATCHKEY_OIDC_TENANT_CLAIM`). |
| identity.proxy.issuer | string | `""` | A gateway in front of Latchkey that signs people in and vouches for them in a signed assertion (`LATCHKEY_PROXY_ISSUER`). Takes the place of `identity.oidc.issuer`. |
| identity.proxy.jwksUrl | string | `""` | Where the gateway publishes its signing keys (`LATCHKEY_PROXY_JWKS_URL`). Required with `identity.proxy.issuer`. |
| identity.serviceIssuer | string | `""` | Issuer of product and other service tokens, the cluster's OIDC issuer in Kubernetes (`LATCHKEY_SERVICE_ISSUER`). Set it, `identity.oidc.issuer` or both, and they must differ. The server reads its keys without credentials, so it must be publicly reachable, as EKS's issuer is. |
| maxStaleness | string | `""` | How long a replica may go without confirming a tenant's policy before checks in that tenant answer `UNAVAILABLE`, as a Go duration (`LATCHKEY_MAX_STALENESS`). Empty uses `5m`. |
| nameOverride | string | `""` | Provide a name in place of `latchkey`. |
| namespaceOverride | string | `""` | Override the namespace used in rendered manifests. |
| observability.otel.endpoint | string | `""` | OTLP endpoint metrics are exported to (`OTEL_EXPORTER_OTLP_ENDPOINT`). Use an `http://` scheme for plaintext in-cluster collectors. Empty exports nothing. |
| observability.otel.protocol | string | `""` | OTLP transport (`OTEL_EXPORTER_OTLP_PROTOCOL`), `grpc` (port 4317) or `http/protobuf` (port 4318). Empty uses `grpc`. |
| observability.otel.resourceAttributes | object | `{}` | Resource attributes added to every metric (`OTEL_RESOURCE_ATTRIBUTES`), such as `io.getgalaxy.tenant.id: acme`. Only used when `endpoint` is set. |
| operators | list | `[]` | Instance operators, such as `service:management` (`LATCHKEY_OPERATORS`). |
| podLabels | object | `{}` | Labels added to the server and migration pods. |
| postgresql.auth.database | string | `"latchkey"` | Database created by the vendored PostgreSQL chart. |
| postgresql.auth.postgresPassword | string | required when `postgresql.enabled=true` | Password for the vendored PostgreSQL's `postgres` superuser, which runs `install.sql` on first boot. |
| postgresql.backup.enabled | bool | `false` | Enable daily logical dumps (`pg_dumpall`) of the vendored PostgreSQL to a dedicated PVC. See `backup.cronjob.*` in the upstream chart for schedule and storage options. |
| postgresql.enabled | bool | `false` | Enable the vendored Bitnami PostgreSQL chart for local or test clusters. The chart then builds both connection strings, creates Latchkey's roles and schema on the database's first boot, and migrates after install and upgrade. See the [Bitnami PostgreSQL chart](https://artifacthub.io/packages/helm/bitnami/postgresql) for additional configuration. |
| postgresql.fullnameOverride | string | `"latchkey-postgresql"` | Full name override for the vendored PostgreSQL release, which is also the host the connection strings name. |
| postgresql.image.digest | string | `"sha256:c5c2e2bddd4547517ad9c67eea9ac60066b259b56402ba40d162182ab552b442"` | The vendored PostgreSQL image, pinned by digest |
| postgresql.primary.initdb.scriptsSecret | string | `"latchkey-postgresql-install"` | Secret this chart creates with `install.sql` and the role passwords. |
| postgresql.primary.persistence.size | string | `"8Gi"` | PVC size for the vendored PostgreSQL primary. |
| postgresql.primary.readinessProbe.failureThreshold | int | `2` |  |
| postgresql.primary.resources | object | `{"limits":{"memory":"1Gi"},"requests":{"cpu":"250m","memory":"512Mi"}}` | Resources for the vendored PostgreSQL primary. Overrides the upstream `nano` preset (192Mi memory limit), which risks OOM kills and unclean shutdowns under real load. |
| postgresql.primary.startupProbe.enabled | bool | `true` |  |
| postgresql.primary.startupProbe.failureThreshold | int | `30` |  |
| postgresql.primary.startupProbe.initialDelaySeconds | int | `0` |  |
| postgresql.primary.startupProbe.periodSeconds | int | `10` |  |
| postgresql.primary.startupProbe.successThreshold | int | `1` |  |
| postgresql.primary.startupProbe.timeoutSeconds | int | `5` |  |
| server.affinity | object | `{}` | Affinity for the server and migration pods. |
| server.extraEnv | list | `[]` | Extra environment variables for the server container, as EnvVar entries. |
| server.extraEnvFrom | list | `[]` | Extra `envFrom` sources for the server container. |
| server.image.pullPolicy | string | `"IfNotPresent"` | Server image pull policy. |
| server.image.pullSecrets | list | `[]` | Image pull secrets for the server and the migration Job. |
| server.image.repository | string | `"ghcr.io/galaxy-io/latchkey/server"` | Server image repository. |
| server.image.tag | string | `""` (defaults to chart appVersion) | Server image tag. |
| server.ingress.annotations | object | `{}` | Annotations for the Ingress. |
| server.ingress.className | string | `""` | IngressClass name, such as `nginx` or `alb`. Empty uses the cluster default. |
| server.ingress.enabled | bool | `false` | Enable an Ingress for the API and the admin UI. |
| server.ingress.hosts | list | `["latchkey.example.com"]` | Hostnames served by the Ingress. |
| server.ingress.path | string | `"/"` | Path served by the Ingress. The server serves its API at the root, so a path other than `/` needs a rewrite annotation for your controller. |
| server.ingress.pathType | string | `"Prefix"` | PathType for the path. |
| server.ingress.tls | list | `[]` | Ingress TLS configuration, passed through verbatim. |
| server.networkPolicy.enabled | bool | `false` | Admit traffic to the server only from `server.networkPolicy.from`. The cluster's network plugin must enforce NetworkPolicy. |
| server.networkPolicy.from | list | `[]` | NetworkPolicyPeer entries allowed to reach the server port, such as the products, the directory owner and the ingress controller. Required when enabled. |
| server.nodeSelector | object | `{}` | Node selector for the server and migration pods. |
| server.replicas | int | `1` | Number of server replicas. Above 1 the chart adds a PodDisruptionBudget. |
| server.resources | object | `{}` | Server resource requests and limits. |
| server.service.annotations | object | `{}` | Annotations for the Service. |
| server.service.port | int | `8080` | Service and container port. |
| server.service.type | string | `"ClusterIP"` | Service type. |
| server.serviceAccount.annotations | object | `{}` | Annotations for the chart-created ServiceAccount. |
| server.serviceAccount.name | string | `""` | Existing ServiceAccount name for the server. When set, the chart does not create one. |
| server.tolerations | list | `[]` | Tolerations for the server and migration pods. |
| ui.oidcClientId | string | `""` | The admin UI's public client at the users' identity provider (`LATCHKEY_UI_OIDC_CLIENT_ID`). Empty leaves the UI's sign-in off. |
