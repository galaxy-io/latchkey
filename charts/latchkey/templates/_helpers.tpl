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


{{/* User's existingSecret, else the chart's own Secret. */}}
{{- define "latchkey.secretName" -}}
{{- .Values.existingSecret | default (printf "%s-runtime" (include "latchkey.fullname" .)) -}}
{{- end -}}

{{/* User's existingMigrateSecret, else the chart's own migration Secret. */}}
{{- define "latchkey.migrateSecretName" -}}
{{- .Values.existingMigrateSecret | default (printf "%s-migrate" (include "latchkey.fullname" .)) -}}
{{- end -}}
