{{- define "varco.name" -}}
varco
{{- end -}}

{{/* Release name, shortened to what a Service name can hold. */}}
{{- define "varco.fullname" -}}
{{- if contains "varco" .Release.Name -}}
{{- .Release.Name | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- printf "%s-varco" .Release.Name | trunc 63 | trimSuffix "-" -}}
{{- end -}}
{{- end -}}

{{- define "varco.labels" -}}
app.kubernetes.io/name: {{ include "varco.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" }}
{{- end -}}

{{- define "varco.selectorLabels" -}}
app.kubernetes.io/name: {{ include "varco.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}

{{/* Port of config.listenAddress, which both the container and the probes use. */}}
{{- define "varco.port" -}}
{{- last (splitList ":" .Values.config.listenAddress) -}}
{{- end -}}

{{/* The Service of the metrics, whose name has room for its ending. */}}
{{- define "varco.metricsName" -}}
{{- printf "%s-metrics" (include "varco.fullname" . | trunc 55 | trimSuffix "-") -}}
{{- end -}}

{{/* The Service that the recorded calls are sent to. */}}
{{- define "varco.recordingName" -}}
{{- printf "%s-recording" (include "varco.fullname" . | trunc 53 | trimSuffix "-") -}}
{{- end -}}

{{/* Claim of the database: the one given, or the one the chart creates. */}}
{{- define "varco.claim" -}}
{{- default (include "varco.fullname" .) .Values.persistence.existingClaim -}}
{{- end -}}
