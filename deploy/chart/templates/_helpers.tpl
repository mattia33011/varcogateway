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

{{/* What belongs to the recorder. Its labels are its own, like those of the verifier. */}}
{{- define "varco.recorderName" -}}
{{- printf "%s-recorder" (include "varco.fullname" . | trunc 54 | trimSuffix "-") -}}
{{- end -}}

{{/* The Secret with the certificate of the recorder, which Varco fills. */}}
{{- define "varco.recorderCertificate" -}}
{{- printf "%s-tls" (include "varco.recorderName" .) -}}
{{- end -}}

{{- define "varco.recorderSelectorLabels" -}}
app.kubernetes.io/name: varco-recorder
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}

{{- define "varco.recorderLabels" -}}
{{ include "varco.recorderSelectorLabels" . }}
app.kubernetes.io/component: recorder
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" }}
{{- end -}}

{{/* The policies that stay on the Gateways of Envoy Gateway while recording is turned on, as a list. */}}
{{- define "varco.recordingPolicies" -}}
{{- $names := list -}}
{{- range $class := .Values.config.gatewayClasses -}}
{{- if eq $class.driver "envoy-gateway" -}}
{{- range $class.gateways -}}
{{- $names = append $names (printf "varco-recording-%s.%s" .namespace .name) -}}
{{- end -}}
{{- end -}}
{{- end -}}
{{- $names | sortAlpha | uniq | toJson -}}
{{- end -}}

{{/* Claim of the database: the one given, or the one the chart creates. */}}
{{- define "varco.claim" -}}
{{- default (include "varco.fullname" .) .Values.persistence.existingClaim -}}
{{- end -}}

{{/* The files of PostgreSQL, the same in the panel and in the copy of the history. */}}
{{- define "varco.postgresqlMounts" -}}
{{- with .Values.postgresql -}}
{{- if .passwordSecret.name }}
- name: postgresql-password
  mountPath: /etc/varco/postgresql
  readOnly: true
{{- end }}
{{- if and .tls .caSecret.name }}
- name: postgresql-ca
  mountPath: /etc/varco/postgresql-ca
  readOnly: true
{{- end }}
{{- end }}
{{- end -}}

{{- define "varco.postgresqlVolumes" -}}
{{- with .Values.postgresql -}}
{{- if .passwordSecret.name }}
- name: postgresql-password
  secret:
    secretName: {{ .passwordSecret.name }}
    defaultMode: 0440
    items: [{key: {{ .passwordSecret.key }}, path: password}]
{{- end }}
{{- if and .tls .caSecret.name }}
- name: postgresql-ca
  secret:
    secretName: {{ .caSecret.name }}
    items: [{key: {{ .caSecret.key }}, path: ca.crt}]
{{- end }}
{{- end }}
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
