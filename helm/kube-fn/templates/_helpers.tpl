{{/*
Expand the name of the chart.
*/}}
{{- define "kube-fn.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/*
Create a default fully qualified app name.
*/}}
{{- define "kube-fn.fullname" -}}
{{- if .Values.fullnameOverride }}
{{- .Values.fullnameOverride | trunc 63 | trimSuffix "-" }}
{{- else }}
{{- $name := default .Chart.Name .Values.nameOverride }}
{{- if contains $name .Release.Name }}
{{- .Release.Name | trunc 63 | trimSuffix "-" }}
{{- else }}
{{- printf "%s-%s" .Release.Name $name | trunc 63 | trimSuffix "-" }}
{{- end }}
{{- end }}
{{- end }}

{{/*
Create chart name and version as used by the chart label.
*/}}
{{- define "kube-fn.chart" -}}
{{- printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" }}
{{- end }}

{{/*
Common labels
*/}}
{{- define "kube-fn.labels" -}}
helm.sh/chart: {{ include "kube-fn.chart" . }}
{{ include "kube-fn.selectorLabels" . }}
{{- if .Chart.AppVersion }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
{{- end }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end }}

{{/*
Selector labels
*/}}
{{- define "kube-fn.selectorLabels" -}}
app.kubernetes.io/name: {{ include "kube-fn.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end }}

{{/*
Operator labels
*/}}
{{- define "kube-fn.operator.labels" -}}
{{ include "kube-fn.labels" . }}
app.kubernetes.io/component: operator
{{- end }}

{{/*
Gateway labels
*/}}
{{- define "kube-fn.gateway.labels" -}}
{{ include "kube-fn.labels" . }}
app.kubernetes.io/component: gateway
{{- end }}

{{/*
Operator selector labels
*/}}
{{- define "kube-fn.operator.selectorLabels" -}}
app.kubernetes.io/name: fn-operator
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/component: operator
{{- end }}

{{/*
Gateway selector labels
*/}}
{{- define "kube-fn.gateway.selectorLabels" -}}
app.kubernetes.io/name: fn-gateway
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/component: gateway
{{- end }}

{{/*
Create the name of the operator service account.
*/}}
{{- define "kube-fn.operator.serviceAccountName" -}}
{{- if .Values.rbac.create }}
{{- printf "%s-operator" (include "kube-fn.fullname" .) }}
{{- else }}
{{- default "default" .Values.operator.serviceAccountName }}
{{- end }}
{{- end }}

{{/*
Create the name of the gateway service account.
*/}}
{{- define "kube-fn.gateway.serviceAccountName" -}}
{{- if .Values.rbac.create }}
{{- printf "%s-gateway" (include "kube-fn.fullname" .) }}
{{- else }}
{{- default "default" .Values.gateway.serviceAccountName }}
{{- end }}
{{- end }}

{{/*
Operator image
*/}}
{{- define "kube-fn.operator.image" -}}
{{- $tag := .Values.operator.image.tag | default .Chart.AppVersion }}
{{- printf "%s:%s" .Values.operator.image.repository $tag }}
{{- end }}

{{/*
Gateway image
*/}}
{{- define "kube-fn.gateway.image" -}}
{{- $tag := .Values.gateway.image.tag | default .Chart.AppVersion }}
{{- printf "%s:%s" .Values.gateway.image.repository $tag }}
{{- end }}
