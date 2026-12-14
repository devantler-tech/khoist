{{- define "data-product-controller.fullname" -}}
{{- printf "%s" .Release.Name | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{- define "data-product-controller.labels" -}}
app.kubernetes.io/name: data-product-controller
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" }}
{{- end -}}

{{- define "data-product-controller.imageDigest" -}}
{{- if .Values.image.digest -}}
{{ .Values.image.digest }}
{{- else if and .Values.image.releaseDigest (not .Values.image.tag) (eq .Values.image.repository "ghcr.io/devantler-tech/khoist") -}}
{{ .Values.image.releaseDigest }}
{{- end -}}
{{- end -}}

{{- define "data-product-controller.image" -}}
{{- $digest := include "data-product-controller.imageDigest" . -}}
{{- if $digest -}}
{{ printf "%s@%s" .Values.image.repository $digest }}
{{- else -}}
{{ printf "%s:%s" .Values.image.repository (.Values.image.tag | default (trimPrefix "v" .Chart.AppVersion)) }}
{{- end -}}
{{- end -}}
