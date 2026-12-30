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

{{/* Not empty when there is a verifier: a GatewayClass uses the driver that needs it, or it was asked for. */}}
{{- define "varco.usesVerifier" -}}
{{- if or .Values.verifier.enabled .Values.verifier.store.address -}}yes{{- end -}}
{{- range .Values.config.gatewayClasses -}}
{{- if eq .driver "envoy-gateway" -}}yes{{- end -}}
{{- end -}}
{{- end -}}

{{/* What belongs to the verifier. Its labels are its own: the Service of the panel must not select it. */}}
{{- define "varco.verifierName" -}}
{{- printf "%s-verifier" (include "varco.fullname" . | trunc 54 | trimSuffix "-") -}}
{{- end -}}

{{/* The Secret with the authority that Varco makes certificates with. */}}
{{- define "varco.authority" -}}
{{- printf "%s-authority" (include "varco.fullname" . | trunc 53 | trimSuffix "-") -}}
{{- end -}}

{{/* The Secret with the certificate of the verifier: the one given, or the one Varco fills. */}}
{{- define "varco.verifierCertificate" -}}
{{- default (printf "%s-tls" (include "varco.verifierName" .)) .Values.verifier.certificateSecret -}}
{{- end -}}

{{- define "varco.verifierSelectorLabels" -}}
app.kubernetes.io/name: varco-verifier
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}

{{- define "varco.verifierLabels" -}}
{{ include "varco.verifierSelectorLabels" . }}
app.kubernetes.io/component: verifier
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" }}
{{- end -}}
