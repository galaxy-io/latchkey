#!/usr/bin/env bash
# Lints the Helm chart and checks what its security notes promise against the
# rendered manifests. Needs helm and yq (mikefarah, v4).
set -euo pipefail

chart="$(dirname "$0")/../charts/latchkey"
identity=(--set identity.oidc.audience=latchkey --set identity.serviceIssuer=https://issuer.example.com)
base=("${identity[@]}" --set database.dsn=postgres://app --set database.ownerDsn=postgres://owner)

fail() { echo "chart-check: $*" >&2; exit 1; }

# The vendored PostgreSQL chart must be present to render at all, enabled or not.
helm repo add bitnami https://charts.bitnami.com/bitnami --force-update > /dev/null
helm dependency build "$chart" > /dev/null

render() { helm template latchkey "$chart" "$@"; }

# secretKeys lists the Secret keys a workload's first container reads, as
# name/key pairs.
# refuses asserts a render fails with a message containing want.
refuses() {
  local want=$1 err
  shift
  if err=$(render "$@" 2>&1 > /dev/null); then fail "rendered, want an error about: $want"; fi
  grep -qF "$want" <<<"$err" || fail "want an error about \"$want\", got: $err"
}

# noWholeSecrets asserts a workload takes no Secret whole, through envFrom or
# a volume, so it can read only the keys it names.
noWholeSecrets() {
  [[ $(yq '[.spec.template.spec.containers[].envFrom[] | select(.secretRef)] | length') == 0 ]] \
    || fail "$1 must not take a Secret through envFrom"
}

secretKeys() {
  yq '[.spec.template.spec.containers[0].env[] | select(.valueFrom.secretKeyRef) | .valueFrom.secretKeyRef.name + "/" + .valueFrom.secretKeyRef.key] | join(",")'
}

# kind selects one rendered document by kind, plus a name suffix when given.
doc() {
  local manifests=$1 kind=$2 suffix=${3:-}
  yq "select(.kind == \"$kind\" and (.metadata.name | test(\"$suffix\$\")))" <<<"$manifests"
}

helm lint --quiet "$chart" "${base[@]}"

out=$(render "${base[@]}")
deploy=$(doc "$out" Deployment)
job=$(doc "$out" Job)

# The server holds only latchkey_app credentials.
[[ $(secretKeys <<<"$deploy") == latchkey/postgres-dsn ]] || fail "the server must read only postgres-dsn"
grep -q postgres-owner-dsn <<<"$deploy" && fail "the server must never reference postgres-owner-dsn"
noWholeSecrets "the server" <<<"$deploy"
[[ $(yq '[.spec.template.spec.volumes[] | select(.secret)] | length' <<<"$deploy") == 0 ]] \
  || fail "the server must not mount a Secret"
[[ -z $(doc "$out" ConfigMap | yq '.data | keys | .[] | select(test("DSN"))') ]] \
  || fail "no connection string may sit in the ConfigMap"

# The owner credentials reach only the migration Job, and only while it runs.
[[ $(secretKeys <<<"$job") == latchkey-migrate/postgres-owner-dsn ]] || fail "the migration Job must read postgres-owner-dsn"
owner=$(doc "$out" Secret -migrate)
[[ $(yq '.metadata.annotations."helm.sh/hook"' <<<"$owner") == pre-install,pre-upgrade ]] \
  || fail "the owner Secret must be a migration hook, not a release resource"
[[ $(yq '.metadata.annotations."helm.sh/hook-delete-policy"' <<<"$owner") == *hook-succeeded* ]] \
  || fail "the owner Secret must be deleted once the migration succeeds"
(( $(yq '.metadata.annotations."helm.sh/hook-weight"' <<<"$owner") < $(yq '.metadata.annotations."helm.sh/hook-weight"' <<<"$job") )) \
  || fail "the owner Secret must be created before the migration Job"
[[ $(doc "$out" Secret latchkey | yq '.data | keys | join(",")') == postgres-dsn ]] \
  || fail "the server's Secret must hold only postgres-dsn"

# The server runs unprivileged, without a service account token.
[[ $(yq '.spec.template.spec.automountServiceAccountToken' <<<"$deploy") == false ]] || fail "server pods must not mount a token"
[[ $(yq '.spec.template.spec.securityContext.runAsNonRoot' <<<"$deploy") == true ]] || fail "server pods must not run as root"
[[ $(yq '.spec.template.spec.containers[0].securityContext.readOnlyRootFilesystem' <<<"$deploy") == true ]] \
  || fail "the server's root filesystem must be read-only"

# With an existing Secret the chart creates none, and migration reads the owner key from it.
out=$(render "${identity[@]}" --set existingSecret=byo)
[[ -z $(doc "$out" Secret) ]] || fail "existingSecret must stop the chart creating Secrets"
[[ $(doc "$out" Job | secretKeys) == byo/postgres-owner-dsn ]] || fail "the migration Job must read the existing Secret"
[[ $(doc "$out" Deployment | secretKeys) == byo/postgres-dsn ]] || fail "the server must read the existing Secret"
doc "$out" Deployment | noWholeSecrets "the server, with an existing Secret holding both keys,"

# Only the listed peers reach the server, and turning the policy on with none fails.
out=$(render "${base[@]}" --set server.networkPolicy.enabled=true \
  --set 'server.networkPolicy.from[0].podSelector.matchLabels.app=filament')
policy=$(doc "$out" NetworkPolicy)
[[ $(yq '.spec.ingress | length' <<<"$policy") == 1 ]] || fail "the policy must have one ingress rule"
[[ $(yq '.spec.ingress[0].from | length' <<<"$policy") == 1 ]] || fail "the policy must admit only the listed peers"
[[ $(yq '.spec.ingress[0].from[0].podSelector.matchLabels.app' <<<"$policy") == filament ]] || fail "the policy lost its peer"
# A rule with no peers would admit everyone.
refuses "needs at least one peer" "${base[@]}" --set server.networkPolicy.enabled=true
[[ -z $(doc "$(render "${base[@]}")" NetworkPolicy) ]] || fail "the policy must be off by default"

# Required values are refused, not defaulted.
db=(--set database.dsn=x --set database.ownerDsn=y)
refuses "identity.oidc.audience is required" --set identity.serviceIssuer=https://i "${db[@]}"
refuses "set identity.oidc.issuer, identity.serviceIssuer or both" --set identity.oidc.audience=x "${db[@]}"
refuses "must differ" --set identity.oidc.audience=x --set identity.oidc.issuer=https://i --set identity.serviceIssuer=https://i "${db[@]}"
refuses "database.dsn is required" "${identity[@]}" --set database.ownerDsn=y
refuses "database.ownerDsn is required" "${identity[@]}" --set database.dsn=y
render "${identity[@]}" --set database.dsn=y --set database.migrate=false > /dev/null \
  || fail "ownerDsn is not needed without migrations"

# Values reach the server as the variables it reads.
out=$(render "${base[@]}" --set domains.filament=service:filament --set domains.alchemy=service:alchemy \
  --set 'operators={service:management,service:ops}' --set server.replicas=2)
cm=$(doc "$out" ConfigMap)
[[ $(yq '.data.LATCHKEY_DOMAINS' <<<"$cm") == alchemy=service:alchemy,filament=service:filament ]] || fail "LATCHKEY_DOMAINS is wrong"
[[ $(yq '.data.LATCHKEY_OPERATORS' <<<"$cm") == service:management,service:ops ]] || fail "LATCHKEY_OPERATORS is wrong"
[[ -n $(doc "$out" PodDisruptionBudget) ]] || fail "two replicas need a PodDisruptionBudget"
[[ $(yq '.data | has("LATCHKEY_DIRECTORY_OWNER")' <<<"$cm") == false ]] || fail "an unset directoryOwner must render nothing"
cm=$(doc "$(render "${base[@]}" --set directoryOwner=service:management)" ConfigMap)
[[ $(yq '.data.LATCHKEY_DIRECTORY_OWNER' <<<"$cm") == service:management ]] || fail "LATCHKEY_DIRECTORY_OWNER is wrong"
cm=$(doc "$(render "${base[@]}" --set directoryOwner=service:management --set bootstrap.tenant=acme --set bootstrap.groups.admins=admin --set bootstrap.groups.members=creator)" ConfigMap)
[[ $(yq '.data.LATCHKEY_BOOTSTRAP_GROUPS' <<<"$cm") == admins=admin,members=creator ]] || fail "LATCHKEY_BOOTSTRAP_GROUPS is wrong"
gateway=(--set identity.proxy.issuer=https://app.example.com --set identity.proxy.jwksUrl=https://app.example.com/keys)
cm=$(doc "$(render "${base[@]}" "${gateway[@]}")" ConfigMap)
[[ $(yq '.data.LATCHKEY_PROXY_ISSUER' <<<"$cm") == https://app.example.com ]] || fail "LATCHKEY_PROXY_ISSUER is wrong"
[[ $(yq '.data.LATCHKEY_PROXY_JWKS_URL' <<<"$cm") == https://app.example.com/keys ]] || fail "LATCHKEY_PROXY_JWKS_URL is wrong"
refuses "identity.proxy.issuer and identity.proxy.jwksUrl together" "${base[@]}" --set identity.proxy.issuer=https://app.example.com
refuses "cannot be set with identity.oidc.issuer" "${base[@]}" "${gateway[@]}" --set identity.oidc.issuer=https://i
refuses "identity.proxy.issuer and identity.serviceIssuer must differ" "${base[@]}" "${gateway[@]}" --set identity.serviceIssuer=https://app.example.com

# With the vendored PostgreSQL the chart builds both connection strings, runs
# install.sql on the database's first boot, and migrates after the install,
# since the database does not exist before it. The owner credentials still
# reach only the migration hook.
vendored=("${identity[@]}" --set postgresql.enabled=true --set postgresql.auth.postgresPassword=pg
  --set database.vendored.ownerPassword=owner1 --set database.vendored.appPassword=app1)
helm lint --quiet "$chart" "${vendored[@]}"
out=$(render "${vendored[@]}")
deploy=$(doc "$out" Deployment)
[[ $(doc "$out" StatefulSet | yq '.spec.template.spec.containers[0].image') == *@sha256:* ]] \
  || fail "the vendored PostgreSQL image must be pinned by digest"
[[ $(secretKeys <<<"$deploy") == latchkey/postgres-dsn ]] || fail "with the vendored PostgreSQL, the server must read only postgres-dsn"
grep -q postgres-owner-dsn <<<"$deploy" && fail "with the vendored PostgreSQL, the server must never reference postgres-owner-dsn"
[[ $(doc "$out" Secret '^latchkey' | yq '.data["postgres-dsn"] | @base64d') == \
  "postgres://latchkey_app:app1@latchkey-postgresql:5432/latchkey?sslmode=disable" ]] || fail "the vendored app connection string is wrong"
owner=$(doc "$out" Secret -migrate)
[[ $(yq '.data["postgres-owner-dsn"] | @base64d' <<<"$owner") == \
  "postgres://latchkey_owner:owner1@latchkey-postgresql:5432/latchkey?sslmode=disable" ]] || fail "the vendored owner connection string is wrong"
[[ $(yq '.metadata.annotations."helm.sh/hook"' <<<"$owner") == post-install,post-upgrade ]] \
  || fail "with the vendored PostgreSQL, the owner Secret must be a post-install hook"
[[ $(doc "$out" Job | yq '.metadata.annotations."helm.sh/hook"') == post-install,post-upgrade ]] \
  || fail "with the vendored PostgreSQL, migrations must run after the install"
[[ $(doc "$(render "${vendored[@]}" --set postgresql.primary.service.ports.postgresql=6543)" Secret '^latchkey' \
  | yq '.data["postgres-dsn"] | @base64d') == *@latchkey-postgresql:6543/* ]] \
  || fail "the vendored connection strings must follow the PostgreSQL Service port"
install=$(doc "$out" Secret -install | yq '.stringData."install.sql"')
grep -qF "\set owner_pw 'owner1'" <<<"$install" || fail "install.sql must get latchkey_owner's password"
grep -qF "\set app_pw 'app1'" <<<"$install" || fail "install.sql must get latchkey_app's password"
grep -qF "CREATE SCHEMA latchkey AUTHORIZATION latchkey_owner" <<<"$install" || fail "the install Secret must hold install.sql itself"
refuses "database.vendored.appPassword is required" "${vendored[@]}" --set database.vendored.appPassword=
refuses "must be letters and digits only" "${vendored[@]}" --set "database.vendored.ownerPassword=a'b"
refuses "postgresql.auth.postgresPassword is required" "${vendored[@]}" --set postgresql.auth.postgresPassword=
refuses "namespaceOverride cannot be set" "${vendored[@]}" --set namespaceOverride=other
refuses "existingSecret cannot be set" "${vendored[@]}" --set existingSecret=byo

echo "chart-check: ok"
