{{- define "latchkey.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "latchkey.fullname" -}}
{{- if .Values.fullnameOverride -}}
{{- .Values.fullnameOverride | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- $name := default .Chart.Name .Values.nameOverride -}}
{{- if contains $name .Release.Name -}}
{{- .Release.Name | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- printf "%s-%s" .Release.Name $name | trunc 63 | trimSuffix "-" -}}
{{- end -}}
{{- end -}}
{{- end -}}

{{- define "latchkey.chart" -}}
{{- printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "latchkey.labels" -}}
helm.sh/chart: {{ include "latchkey.chart" . }}
{{ include "latchkey.selectorLabels" . }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
app.kubernetes.io/part-of: latchkey
{{- with .Values.commonLabels }}
{{ toYaml . }}
{{- end }}
{{- end -}}

{{- define "latchkey.podLabels" -}}
app.kubernetes.io/part-of: latchkey
{{- with .Values.podLabels }}
{{ toYaml . }}
{{- end }}
{{- end -}}

{{- define "latchkey.namespace" -}}
{{- .Values.namespaceOverride | default .Release.Namespace -}}
{{- end -}}

{{- define "latchkey.selectorLabels" -}}
app.kubernetes.io/name: {{ include "latchkey.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}

{{- define "latchkey.server.fullname" -}}
{{- printf "%s-server" (include "latchkey.fullname" .) | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "latchkey.server.labels" -}}
{{ include "latchkey.labels" . }}
app.kubernetes.io/component: server
{{- end -}}

{{- define "latchkey.server.selectorLabels" -}}
{{ include "latchkey.selectorLabels" . }}
app.kubernetes.io/component: server
{{- end -}}

{{- define "latchkey.server.serviceAccountName" -}}
{{- .Values.server.serviceAccount.name | default (include "latchkey.server.fullname" .) -}}
{{- end -}}

{{- define "latchkey.image" -}}
{{- printf "%s:%s" .Values.server.image.repository (.Values.server.image.tag | default .Chart.AppVersion) -}}
{{- end -}}

{{/* Migrations run before the server changes, except with the vendored
     PostgreSQL, which does not exist until the release's resources do. */}}
{{- define "latchkey.migrateHook" -}}
{{- if .Values.postgresql.enabled -}}post-install,post-upgrade{{- else -}}pre-install,pre-upgrade{{- end -}}
{{- end -}}

{{/* A vendored PostgreSQL role's password, refused unless letters and digits,
     so it needs no quoting in a connection string or psql. */}}
{{- define "latchkey.vendoredPassword" -}}
{{- $value := required (printf "database.vendored.%s is required when postgresql.enabled is true" .name) (toString (.value | default "")) -}}
{{- if not (regexMatch "^[A-Za-z0-9]+$" $value) -}}
{{- fail (printf "database.vendored.%s must be letters and digits only" .name) -}}
{{- end -}}
{{- $value -}}
{{- end -}}

{{/* A connection string to the vendored PostgreSQL as role, with password. */}}
{{- define "latchkey.vendoredDsn" -}}
{{- $port := dig "primary" "service" "ports" "postgresql" 5432 .root.Values.postgresql -}}
{{- printf "postgres://%s:%s@%s:%v/%s?sslmode=disable" .role .password .root.Values.postgresql.fullnameOverride $port .root.Values.postgresql.auth.database -}}
{{- end -}}

{{/* latchkey_app's connection string: built for the vendored PostgreSQL, else database.dsn. */}}
{{- define "latchkey.appDsn" -}}
{{- if .Values.postgresql.enabled -}}
{{- include "latchkey.vendoredDsn" (dict "root" . "role" "latchkey_app" "password" (include "latchkey.vendoredPassword" (dict "name" "appPassword" "value" .Values.database.vendored.appPassword))) -}}
{{- else -}}
{{- required "database.dsn is required unless existingSecret is set" .Values.database.dsn -}}
{{- end -}}
{{- end -}}

{{/* latchkey_owner's connection string: built for the vendored PostgreSQL, else database.ownerDsn. */}}
{{- define "latchkey.ownerDsn" -}}
{{- if .Values.postgresql.enabled -}}
{{- include "latchkey.vendoredDsn" (dict "root" . "role" "latchkey_owner" "password" (include "latchkey.vendoredPassword" (dict "name" "ownerPassword" "value" .Values.database.vendored.ownerPassword))) -}}
{{- else -}}
{{- required "database.ownerDsn is required when database.migrate is true, unless existingSecret is set" .Values.database.ownerDsn -}}
{{- end -}}
{{- end -}}

{{/* The Secret the server reads postgres-dsn from: the user's, else the chart's. */}}
{{- define "latchkey.secretName" -}}
{{- .Values.existingSecret | default (include "latchkey.fullname" .) -}}
{{- end -}}

{{/* The Secret the migration Job reads postgres-owner-dsn from. The chart's
     own exists only while the migration hook runs. */}}
{{- define "latchkey.migrateSecretName" -}}
{{- .Values.existingSecret | default (printf "%s-migrate" (include "latchkey.fullname" .)) -}}
{{- end -}}

{{/* Comma-separated key=value pairs, escaped as OTEL_RESOURCE_ATTRIBUTES expects. */}}
{{- define "latchkey.otelResourceAttributes" -}}
{{- $pairs := list -}}
{{- range $key, $value := . -}}
{{- $pairs = append $pairs (printf "%s=%s" $key (toString $value | replace "%" "%25" | replace "," "%2C")) -}}
{{- end -}}
{{- join "," $pairs -}}
{{- end -}}

{{/* The pod and container security settings every Latchkey pod runs with. */}}
{{- define "latchkey.podSecurityContext" -}}
runAsNonRoot: true
runAsUser: 65532
runAsGroup: 65532
seccompProfile:
  type: RuntimeDefault
{{- end -}}

{{- define "latchkey.containerSecurityContext" -}}
allowPrivilegeEscalation: false
readOnlyRootFilesystem: true
capabilities:
  drop: ["ALL"]
{{- end -}}
