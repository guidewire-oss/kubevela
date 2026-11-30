{{/*
Names.

With the default values the chart keeps the fixed names it has always used
(gateway-deployment, gateway-service, ServiceAccount cluster-gateway), so an
existing standalone install upgrades in place.

A parent chart, or anyone who installs more than one release, turns that off
with legacyNames=false, nameOverride or fullnameOverride. Names are then
derived from the release: <release>-<chart name>. deployment.name,
service.name and serviceAccount.name override single names. All of them go
through tpl, so a parent chart can pass "{{ .Release.Name }}-..." as a value.
*/}}
{{- define "cluster-gateway.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 63 | trimSuffix "-" -}}
{{- end -}}

{{/* "true" when the fixed names of the standalone chart are in use. */}}
{{- define "cluster-gateway.legacyNames" -}}
{{- if and .Values.legacyNames (not .Values.nameOverride) (not .Values.fullnameOverride) -}}true{{- end -}}
{{- end -}}

{{/*
<release>-<chart name>, or fullnameOverride. Unlike the usual Helm helper it
does not drop the chart name when the release name contains it: the result
must not depend on what the release happens to be called.
*/}}
{{- define "cluster-gateway.fullname" -}}
{{- if .Values.fullnameOverride -}}
{{- tpl .Values.fullnameOverride . | trunc 63 | trimSuffix "-" -}}
{{- else -}}
{{- printf "%s-%s" .Release.Name (include "cluster-gateway.name" .) | trunc 63 | trimSuffix "-" -}}
{{- end -}}
{{- end -}}

{{/* The prefix of every name that is not fixed: "cluster-gateway", or the fullname. */}}
{{- define "cluster-gateway.prefix" -}}
{{- if include "cluster-gateway.legacyNames" . -}}cluster-gateway{{- else -}}{{ include "cluster-gateway.fullname" . }}{{- end -}}
{{- end -}}

{{- define "cluster-gateway.deploymentName" -}}
{{- if .Values.deployment.name -}}{{ tpl .Values.deployment.name . }}
{{- else if include "cluster-gateway.legacyNames" . -}}gateway-deployment
{{- else -}}{{ include "cluster-gateway.fullname" . }}{{- end -}}
{{- end -}}

{{- define "cluster-gateway.serviceName" -}}
{{- if .Values.service.name -}}{{ tpl .Values.service.name . }}
{{- else if include "cluster-gateway.legacyNames" . -}}gateway-service
{{- else -}}{{ include "cluster-gateway.fullname" . }}-service{{- end -}}
{{- end -}}

{{/*
The ServiceAccount the gateway pod runs as. With serviceAccount.create=false
it is an existing account, and "default" when no name is given.
*/}}
{{- define "cluster-gateway.serviceAccountName" -}}
{{- if .Values.serviceAccount.name -}}{{ tpl .Values.serviceAccount.name . }}
{{- else if .Values.serviceAccount.create -}}{{ include "cluster-gateway.prefix" . }}
{{- else -}}default{{- end -}}
{{- end -}}

{{/* The namespace the gateway reads cluster Secrets and provider registrations from. */}}
{{- define "cluster-gateway.secretNamespace" -}}
{{- default .Release.Namespace .Values.secretNamespace -}}
{{- end -}}

{{/* The labels that select the gateway pods. */}}
{{- define "cluster-gateway.selectorLabels" -}}
{{- if .Values.selectorLabels -}}
{{- range $k, $v := .Values.selectorLabels }}
{{ $k }}: {{ tpl (toString $v) $ | quote }}
{{- end }}
{{- else if include "cluster-gateway.legacyNames" . -}}
app: gateway
{{- else -}}
app.kubernetes.io/name: {{ include "cluster-gateway.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}
{{- end -}}

{{/* Labels added to every object of the gateway when commonLabels is set. */}}
{{- define "cluster-gateway.commonLabels" -}}
{{- with .Values.commonLabels }}
{{ toYaml . }}
{{- end }}
{{- end -}}

{{/* The gateway image. `image` is a string (the repository, with `tag` beside it) or a map. */}}
{{- define "cluster-gateway.image" -}}
{{- $defaultTag := print "v" .Chart.Version -}}
{{- if kindIs "string" .Values.image -}}
{{ .Values.imageRegistry }}{{ .Values.image }}:{{ .Values.tag | default $defaultTag }}
{{- else -}}
{{ .Values.imageRegistry }}{{ .Values.image.repository }}:{{ .Values.image.tag | default .Values.tag | default $defaultTag }}
{{- end -}}
{{- end -}}

{{- define "cluster-gateway.imagePullPolicy" -}}
{{- if kindIs "string" .Values.image -}}{{ .Values.imagePullPolicy }}
{{- else -}}{{ .Values.image.pullPolicy | default .Values.imagePullPolicy }}{{- end -}}
{{- end -}}

{{/* "true" when any provider of this chart is enabled. */}}
{{- define "cluster-gateway.anyProviderEnabled" -}}
{{- if or .Values.providers.aws.enabled .Values.providers.azure.enabled .Values.providers.gcp.enabled -}}true{{- end -}}
{{- end -}}

{{/*
"true" when the gateway runs with the ClusterCredentialPlugins feature gate:
asked for, or forced on because a provider is enabled. A provider behind a
gateway with the gate off would be installed and never called.
*/}}
{{- define "cluster-gateway.credentialPluginsEnabled" -}}
{{- if hasKey .Values.featureGates "ClusterCredentialPlugins" -}}
{{- if and (include "cluster-gateway.anyProviderEnabled" .) (not (index .Values.featureGates "ClusterCredentialPlugins")) -}}
{{- fail "a provider is enabled under providers, but featureGates.ClusterCredentialPlugins is false. Remove that entry or disable the provider." -}}
{{- end -}}
{{- if index .Values.featureGates "ClusterCredentialPlugins" -}}true{{- end -}}
{{- else if or .Values.featureGate.clusterCredentialPlugins (include "cluster-gateway.anyProviderEnabled" .) -}}true{{- end -}}
{{- end -}}

{{/*
The value of --feature-gates: the featureGate.* switches, then the
featureGates map, which wins. Sorted, so the pod does not roll on a reorder.
*/}}
{{- define "cluster-gateway.featureGates" -}}
{{- $gates := dict -}}
{{- if .Values.featureGate.healthiness }}{{- $_ := set $gates "HealthinessCheck" true }}{{- end -}}
{{- if .Values.featureGate.secretCache }}{{- $_ := set $gates "SecretCache" true }}{{- end -}}
{{- range $k, $v := .Values.featureGates }}{{- $_ := set $gates $k $v }}{{- end -}}
{{- if include "cluster-gateway.credentialPluginsEnabled" . }}{{- $_ := set $gates "ClusterCredentialPlugins" true }}{{- end -}}
{{- $out := list -}}
{{- range $k := keys $gates | sortAlpha }}{{- $out = append $out (printf "%s=%v" $k (get $gates $k)) }}{{- end -}}
{{- join "," $out -}}
{{- end -}}

{{/* The name of the aggregated APIService. */}}
{{- define "cluster-gateway.apiServiceName" -}}
v1alpha1.cluster.core.oam.dev
{{- end -}}

{{/* The Secret that holds the serving certificate of the aggregated API. */}}
{{- define "cluster-gateway.tlsSecretName" -}}
{{- if .Values.secureTLS.secretName -}}{{ tpl .Values.secureTLS.secretName . }}
{{- else -}}{{ include "cluster-gateway.prefix" . }}-tls{{- end -}}
{{- end -}}

{{- define "cluster-gateway.proxyConfigName" -}}
{{- if .Values.proxyConfig.name -}}{{ tpl .Values.proxyConfig.name . }}
{{- else -}}{{ include "cluster-gateway.prefix" . }}-proxy-config{{- end -}}
{{- end -}}

{{/* The username the gateway calls a provider as. */}}
{{- define "cluster-gateway.callerUsername" -}}
{{- printf "system:serviceaccount:%s:%s" .Release.Namespace (include "cluster-gateway.serviceAccountName" .) -}}
{{- end -}}

{{/* Name of the objects of one provider. Call with (dict "root" $ "name" "aws"). */}}
{{- define "cluster-gateway.providerName" -}}
{{- printf "%s-provider-%s" (include "cluster-gateway.prefix" .root | trunc 48 | trimSuffix "-") .name -}}
{{- end -}}

{{- define "cluster-gateway.providerSelectorLabels" -}}
app.kubernetes.io/name: cluster-gateway-provider-{{ .name }}
app.kubernetes.io/instance: {{ .root.Release.Name }}
{{- end -}}

{{- define "cluster-gateway.providerLabels" -}}
{{ include "cluster-gateway.providerSelectorLabels" . }}
app.kubernetes.io/component: credential-provider
app.kubernetes.io/managed-by: {{ .root.Release.Service }}
helm.sh/chart: {{ printf "%s-%s" .root.Chart.Name .root.Chart.Version | replace "+" "_" | trunc 63 | trimSuffix "-" }}
{{- with .root.Values.commonLabels }}
{{ toYaml . }}
{{- end }}
{{- end -}}
