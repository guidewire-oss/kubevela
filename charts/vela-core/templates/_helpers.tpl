{{/* vim: set filetype=mustache: */}}
{{/*
Expand the name of the chart.
*/}}
{{- define "kubevela.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{/*
Create a default fully qualified app name.
We truncate at 63 chars because some Kubernetes name fields are limited to this (by the DNS naming spec).
If release name contains chart name it will be used as a full name.
*/}}
{{- define "kubevela.fullname" -}}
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

{{/*
Create chart name and version as used by the chart label.
*/}}
{{- define "kubevela.chart" -}}
{{- printf "%s-%s" .Chart.Name .Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{/*
Common labels
*/}}
{{- define "kubevela.labels" -}}
helm.sh/chart: {{ include "kubevela.chart" . }}
{{ include "kubevela.selectorLabels" . }}
{{- if .Chart.AppVersion }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
{{- end }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end -}}

{{/*
Selector labels
*/}}
{{- define "kubevela.selectorLabels" -}}
app.kubernetes.io/name: {{ include "kubevela.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}

{{/*
The values of the cluster-gateway subchart, as this chart sets them. Templates of this
chart read the gateway's port, TLS switch, TLS Secret name and pod labels from here, so
that what vela-core dials and mounts is by construction what the subchart renders.

Names in those values are template strings that the subchart passes through tpl. They
only refer to .Release, which is the same in both charts, so rendering them here gives
the same result.
*/}}
{{- define "kubevela-cluster-gateway.selectorLabels" -}}
{{- $labels := dict -}}
{{- range $k, $v := (index .Values "cluster-gateway").selectorLabels -}}
{{- $_ := set $labels $k (tpl (toString $v) $) -}}
{{- end -}}
{{- toYaml $labels -}}
{{- end -}}

{{- define "kubevela.clusterGateway.port" -}}
{{- (index .Values "cluster-gateway").port -}}
{{- end -}}

{{/* "true" when the gateway serves a certificate from a Secret. */}}
{{- define "kubevela.clusterGateway.secureTLS" -}}
{{- if (index .Values "cluster-gateway").secureTLS.enabled -}}true{{- end -}}
{{- end -}}

{{/* The Secret that holds the serving certificate of the gateway, and its CA. */}}
{{- define "kubevela.clusterGateway.tlsSecretName" -}}
{{- tpl (index .Values "cluster-gateway").secureTLS.secretName . -}}
{{- end -}}

{{/*
Create the name of the service account to use
*/}}
{{- define "kubevela.serviceAccountName" -}}
{{- if .Values.serviceAccount.create -}}
    {{ default (include "kubevela.fullname" .) .Values.serviceAccount.name }}
{{- else -}}
    {{ default "default" .Values.serviceAccount.name }}
{{- end -}}
{{- end -}}

{{/*
Name of the service account vela-cluster-core runs as.

This is the dedicated account the cluster-core ClusterRole and Role are bound to, so the pod
always runs with those least-privilege rules rather than inheriting the main controller's
account (which is bound to cluster-admin unless authentication.enabled is set). It holds no
cloud identity: a cloud identity belongs to a credential provider's own ServiceAccount (see
cluster-gateway.providers).

When serviceAccount.create is false the chart creates no accounts at all, so there is nothing
dedicated to run as and the configured account is used instead.
*/}}
{{- define "kubevela.clusterCoreServiceAccountName" -}}
{{- if .Values.serviceAccount.create -}}
    {{ include "kubevela.fullname" . }}-cluster-core
{{- else -}}
    {{ include "kubevela.serviceAccountName" . }}
{{- end -}}
{{- end -}}

{{/*
systemDefinitionNamespace value defaulter
*/}}
{{- define "systemDefinitionNamespace" -}}
{{- if .Values.systemDefinitionNamespace -}}
    {{ .Values.systemDefinitionNamespace }}
{{- else -}}
    {{ .Release.Namespace }}
{{- end -}}
{{- end -}}
{{/*
Credential cache TTL for vela-cluster-core, in seconds, as an integer.

There is no upper limit. The cache only holds kubeconfig credentials, and one is reused
until the earlier of this value and its own expiry, so a larger value takes effect for a
credential with a distant expiry, such as a long-lived client certificate. The earlier
limit of 900 came from the EKS token lifetime, which no longer passes through
vela-cluster-core.

Zero and below disable caching, which restores per-reconcile materialization.
*/}}
{{- define "kubevela.clusterCore.credentialCacheTTLSeconds" -}}
{{- int .Values.clusterCore.credentialCacheTTLSeconds -}}
{{- end -}}
