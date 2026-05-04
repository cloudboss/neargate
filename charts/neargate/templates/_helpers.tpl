{{/*
Common labels applied to every object in the chart.
*/}}
{{- define "neargate.labels" -}}
helm.sh/chart: {{ .Chart.Name }}-{{ .Chart.Version | replace "+" "_" }}
app.kubernetes.io/name: neargate
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end }}

{{/*
Selector labels shared by both components, plus per-component overrides.
*/}}
{{- define "neargate.selectorLabels" -}}
app.kubernetes.io/name: neargate
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end }}

{{- define "neargate.scheduler.selectorLabels" -}}
{{ include "neargate.selectorLabels" . }}
app.kubernetes.io/component: scheduler
{{- end }}

{{- define "neargate.controller.selectorLabels" -}}
{{ include "neargate.selectorLabels" . }}
app.kubernetes.io/component: controller
{{- end }}

{{/*
Component-scoped resource names. With release name "neargate" these come
out as neargate-scheduler / neargate-controller, matching the original
deploy manifests.
*/}}
{{- define "neargate.scheduler.fullname" -}}
{{ printf "%s-scheduler" .Release.Name }}
{{- end }}

{{- define "neargate.controller.fullname" -}}
{{ printf "%s-controller" .Release.Name }}
{{- end }}

{{- define "neargate.controller.webhookServiceName" -}}
{{ printf "%s-controller-webhook" .Release.Name }}
{{- end }}

{{- define "neargate.controller.tlsSecretName" -}}
{{ printf "%s-controller-tls" .Release.Name }}
{{- end }}

{{/*
Image tag fallback to Chart.AppVersion when the values entry is empty.
*/}}
{{- define "neargate.scheduler.imageTag" -}}
{{- default .Chart.AppVersion .Values.scheduler.image.tag -}}
{{- end }}

{{- define "neargate.controller.imageTag" -}}
{{- default .Chart.AppVersion .Values.controller.image.tag -}}
{{- end }}
