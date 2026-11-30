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

{{- define "kubevela-cluster-gateway.selectorLabels" -}}
app.kubernetes.io/name: {{ include "kubevela.name" . }}-cluster-gateway
app.kubernetes.io/instance: {{ .Release.Name }}-cluster-gateway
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
clusterCore.providers).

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

{{/*
Selector labels of the aws credential provider pods. Deliberately not built on
kubevela.selectorLabels: those select the vela-core pods, and a Service or NetworkPolicy
that matched both would send controller traffic to a provider.
*/}}
{{- define "kubevela-provider-aws.selectorLabels" -}}
app.kubernetes.io/name: {{ include "kubevela.name" . }}-provider-aws
app.kubernetes.io/instance: {{ .Release.Name }}-provider-aws
{{- end -}}

{{/*
Name shared by the aws credential provider's ServiceAccount, Deployment and Service.
*/}}
{{- define "kubevela.providerAWS.fullname" -}}
{{- printf "%s-provider-aws" (include "kubevela.fullname" . | trunc 50 | trimSuffix "-") -}}
{{- end -}}

{{/*
"true" when any credential provider is enabled in this chart. Add each new provider here.
*/}}
{{- define "kubevela.clusterCore.anyProviderEnabled" -}}
{{- if .Values.clusterCore.providers.aws.enabled -}}true{{- end -}}
{{- end -}}

{{/*
"true" when cluster-gateway must run with the ClusterCredentialPlugins feature gate: asked
for explicitly, or forced on because a provider is enabled. A provider behind a gateway
with the gate off would be installed and never called.
*/}}
{{- define "kubevela.clusterGateway.credentialPluginsEnabled" -}}
{{- if or .Values.multicluster.clusterGateway.credentialPlugins.enabled (include "kubevela.clusterCore.anyProviderEnabled" .) -}}true{{- end -}}
{{- end -}}

{{/*
The ServiceAccount username cluster-gateway calls a credential provider as. In this chart
cluster-gateway runs under the vela-core ServiceAccount.
*/}}
{{- define "kubevela.clusterGateway.callerUsername" -}}
{{- printf "system:serviceaccount:%s:%s" .Release.Namespace (include "kubevela.serviceAccountName" . | trim) -}}
{{- end -}}
