{{/*
Everything one credential provider needs. Call with a dict:
  root      the chart context
  name      the provider name: aws, azure, gcp
  values    .Values.providers.<name>
  allowlist the keys of the provider's allowlist file, in order
  egress    extra NetworkPolicy egress rules of this provider (a YAML string)

A provider is a separate pod that holds the cloud identity. cluster-gateway
asks it for the endpoint, the CA and a short-lived credential of a cluster
whose Secret has the type Provider and names it.
*/}}
{{- define "cluster-gateway.provider" -}}
{{- $root := .root }}
{{- $v := .values }}
{{- $ns := $root.Release.Namespace }}
{{- $name := include "cluster-gateway.providerName" . }}
{{- $tlsSecret := printf "%s-tls" $name }}
{{- $caSecret := printf "%s-ca" $name }}
{{- $configMap := printf "%s-config" $name }}
{{- $host := printf "%s.%s.svc" $name $ns }}
{{- $certManager := $root.Values.providers.certManager.enabled }}
{{- $mountPath := printf "/etc/provider-%s" .name }}
{{- /*
The CA is made here, by Helm, because the registration must hold it and Helm
cannot read a certificate that another controller makes later. The provider
needs no write access to the Kubernetes API for it.

On an upgrade the Secret that is already in the cluster is reused. A new CA on
every upgrade would change ca.crt in the registration while running provider
pods still serve the old certificate, and cluster-gateway would refuse them.

lookup returns nothing under `helm template` and `--dry-run`, so those render a
new CA every time. A GitOps tool that renders with `helm template` therefore
rotates it on every sync.
*/ -}}
{{- $caCrt := "" }}
{{- $caKey := "" }}
{{- $tlsCrt := "" }}
{{- $tlsKey := "" }}
{{- if $certManager }}
  {{- $existing := lookup "v1" "Secret" $ns $caSecret }}
  {{- if and $existing $existing.data (index $existing.data "tls.crt") (index $existing.data "tls.key") }}
    {{- $caCrt = index $existing.data "tls.crt" | b64dec }}
    {{- $caKey = index $existing.data "tls.key" | b64dec }}
  {{- else }}
    {{- $ca := genCA (printf "%s-ca" $name) 3650 }}
    {{- $caCrt = $ca.Cert }}
    {{- $caKey = $ca.Key }}
  {{- end }}
{{- else }}
  {{- $existing := lookup "v1" "Secret" $ns $tlsSecret }}
  {{- if and $existing $existing.data (index $existing.data "ca.crt") (index $existing.data "tls.crt") (index $existing.data "tls.key") }}
    {{- $caCrt = index $existing.data "ca.crt" | b64dec }}
    {{- $tlsCrt = index $existing.data "tls.crt" | b64dec }}
    {{- $tlsKey = index $existing.data "tls.key" | b64dec }}
  {{- else }}
    {{- $ca := genCA (printf "%s-ca" $name) 3650 }}
    {{- $cert := genSignedCert $host nil (list $host (printf "%s.cluster.local" $host)) 3650 $ca }}
    {{- $caCrt = $ca.Cert }}
    {{- $tlsCrt = $cert.Cert }}
    {{- $tlsKey = $cert.Key }}
  {{- end }}
{{- end }}
{{- /* The allowlist file. Every key is written, an empty one as []: the
       provider refuses to start without the file. */ -}}
{{- $allowlist := dict }}
{{- range .allowlist }}
  {{- $_ := set $allowlist . (default (list) (index $v .)) }}
{{- end }}
# The {{ .name }} credential provider. The cloud identity is bound to this
# ServiceAccount and to nothing else in the chart.
apiVersion: v1
kind: ServiceAccount
metadata:
  name: {{ $name }}
  namespace: {{ $ns }}
  labels:
    {{- include "cluster-gateway.providerLabels" . | nindent 4 }}
  {{- with $v.serviceAccount.annotations }}
  annotations:
    {{- toYaml . | nindent 4 }}
  {{- end }}
---
# TokenReview is the only Kubernetes access the provider has. It uses it to
# check that a caller is cluster-gateway. Its certificate and its allowlist
# are mounted. A role of its own rather than system:auth-delegator, which
# would also allow SubjectAccessReviews, something a provider never does.
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  name: {{ $name }}:tokenreview
  labels:
    {{- include "cluster-gateway.providerLabels" . | nindent 4 }}
rules:
  - apiGroups: ["authentication.k8s.io"]
    resources: ["tokenreviews"]
    verbs: ["create"]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRoleBinding
metadata:
  name: {{ $name }}:tokenreview
  labels:
    {{- include "cluster-gateway.providerLabels" . | nindent 4 }}
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: ClusterRole
  name: {{ $name }}:tokenreview
subjects:
  - kind: ServiceAccount
    name: {{ $name }}
    namespace: {{ $ns }}
{{- if $certManager }}
---
# The CA of the provider's serving certificate. Helm makes it and keeps it,
# cert-manager signs the serving certificate with it and renews that. The
# provider reads its certificate on every handshake, so a renewal needs no
# restart.
apiVersion: v1
kind: Secret
metadata:
  name: {{ $caSecret }}
  namespace: {{ $ns }}
  labels:
    {{- include "cluster-gateway.providerLabels" . | nindent 4 }}
type: kubernetes.io/tls
data:
  tls.crt: {{ $caCrt | b64enc }}
  tls.key: {{ $caKey | b64enc }}
---
apiVersion: cert-manager.io/v1
kind: Issuer
metadata:
  name: {{ $caSecret }}
  namespace: {{ $ns }}
  labels:
    {{- include "cluster-gateway.providerLabels" . | nindent 4 }}
spec:
  ca:
    secretName: {{ $caSecret }}
---
apiVersion: cert-manager.io/v1
kind: Certificate
metadata:
  name: {{ $tlsSecret }}
  namespace: {{ $ns }}
  labels:
    {{- include "cluster-gateway.providerLabels" . | nindent 4 }}
spec:
  secretName: {{ $tlsSecret }}
  duration: {{ $root.Values.providers.certManager.duration }}
  issuerRef:
    name: {{ $caSecret }}
  dnsNames:
    - {{ $host }}
    - {{ $host }}.cluster.local
{{- else }}
---
apiVersion: v1
kind: Secret
metadata:
  name: {{ $tlsSecret }}
  namespace: {{ $ns }}
  labels:
    {{- include "cluster-gateway.providerLabels" . | nindent 4 }}
type: kubernetes.io/tls
data:
  ca.crt: {{ $caCrt | b64enc }}
  tls.crt: {{ $tlsCrt | b64enc }}
  tls.key: {{ $tlsKey | b64enc }}
{{- end }}
---
# The provider registration, in the namespace cluster-gateway reads cluster
# Secrets from. cluster-gateway finds the provider through the label. Exactly
# one ConfigMap may claim a name.
apiVersion: v1
kind: ConfigMap
metadata:
  name: cluster-credential-plugin-{{ .name }}
  namespace: {{ include "cluster-gateway.secretNamespace" $root }}
  labels:
    cluster.core.oam.dev/cluster-credential-plugin: {{ .name }}
    {{- include "cluster-gateway.providerLabels" . | nindent 4 }}
data:
  endpoint: https://{{ $host }}:8443
  ca.crt: |
    {{- $caCrt | trim | nindent 4 }}
  protocolVersions: v1alpha1
  capabilities: credential,clusterInfo
  # A checked copy of providers/{{ .name }}/template.cue: a Go test fails when
  # files/{{ .name }}.cue differs from it. The provider's own check, in Go,
  # decides every request.
  template.cue: |
    {{- $root.Files.Get (printf "files/%s.cue" .name) | trim | nindent 4 }}
---
# The allowlist. It is the provider's own config and never part of a cluster
# Secret, so whoever can write a cluster Secret cannot widen it. An empty list
# refuses everything it covers.
apiVersion: v1
kind: ConfigMap
metadata:
  name: {{ $configMap }}
  namespace: {{ $ns }}
  labels:
    {{- include "cluster-gateway.providerLabels" . | nindent 4 }}
data:
  config.yaml: |
    {{- range .allowlist }}
    {{- $entries := index $allowlist . }}
    {{- if $entries }}
    {{ . }}:
    {{- range $entries }}
      - {{ . | quote }}
    {{- end }}
    {{- else }}
    {{ . }}: []
    {{- end }}
    {{- end }}
---
apiVersion: v1
kind: Service
metadata:
  name: {{ $name }}
  namespace: {{ $ns }}
  labels:
    {{- include "cluster-gateway.providerLabels" . | nindent 4 }}
spec:
  selector:
    {{- include "cluster-gateway.providerSelectorLabels" . | nindent 4 }}
  ports:
    - name: https
      protocol: TCP
      port: 8443
      targetPort: https
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: {{ $name }}
  namespace: {{ $ns }}
  labels:
    {{- include "cluster-gateway.providerLabels" . | nindent 4 }}
spec:
  replicas: {{ $v.replicas }}
  selector:
    matchLabels:
      {{- include "cluster-gateway.providerSelectorLabels" . | nindent 6 }}
  strategy:
    type: RollingUpdate
    rollingUpdate:
      maxSurge: 1
      maxUnavailable: 0
  template:
    metadata:
      labels:
        {{- include "cluster-gateway.providerSelectorLabels" . | nindent 8 }}
        {{- with $v.podLabels }}
        {{- toYaml . | nindent 8 }}
        {{- end }}
      annotations:
        # Roll the pods when the allowlist changes, so that a narrowed list
        # takes effect at once, and when the CA of the certificate changes.
        checksum/config: {{ $allowlist | toJson | sha256sum }}
        checksum/tls: {{ $caCrt | sha256sum }}
        {{- with $v.podAnnotations }}
        {{- toYaml . | nindent 8 }}
        {{- end }}
    spec:
      {{- with $root.Values.imagePullSecrets }}
      imagePullSecrets:
        {{- toYaml . | nindent 8 }}
      {{- end }}
      serviceAccountName: {{ $name }}
      securityContext:
        runAsNonRoot: true
        seccompProfile:
          type: RuntimeDefault
      containers:
        - name: provider
          image: {{ $root.Values.imageRegistry }}{{ $v.image.repository }}:{{ $v.image.tag | default (print "v" $root.Chart.Version) }}
          imagePullPolicy: {{ $v.image.pullPolicy }}
          securityContext:
            allowPrivilegeEscalation: false
            readOnlyRootFilesystem: true
            capabilities:
              drop:
                - ALL
          args:
            - --bind-address=:8443
            - --tls-cert-file=/etc/credential-plugin/tls/tls.crt
            - --tls-private-key-file=/etc/credential-plugin/tls/tls.key
            # A token for another provider, or for the API server, is no use here.
            - --audience=cluster-gateway.cluster.core.oam.dev/credential-plugin/{{ .name }}
            # Only the ServiceAccount the gateway pod runs as may call.
            - --allowed-caller={{ include "cluster-gateway.callerUsername" $root }}
            - --config={{ $mountPath }}/config.yaml
          ports:
            - name: https
              containerPort: 8443
              protocol: TCP
          # Ready only when the pod can use its cloud identity. A pod that
          # started before its identity took effect stays out of the Service.
          # The check has a 5 second limit of its own.
          readinessProbe:
            httpGet:
              path: /readyz
              port: https
              scheme: HTTPS
            initialDelaySeconds: 5
            periodSeconds: 10
            timeoutSeconds: 6
          livenessProbe:
            httpGet:
              path: /healthz
              port: https
              scheme: HTTPS
            initialDelaySeconds: 15
            periodSeconds: 20
          {{- with $v.resources }}
          resources:
            {{- toYaml . | nindent 12 }}
          {{- end }}
          volumeMounts:
            - name: tls
              mountPath: /etc/credential-plugin/tls
              readOnly: true
            - name: config
              mountPath: {{ $mountPath }}
              readOnly: true
      volumes:
        - name: tls
          secret:
            secretName: {{ $tlsSecret }}
            defaultMode: 420
        - name: config
          configMap:
            name: {{ $configMap }}
            defaultMode: 420
      {{- with $root.Values.nodeSelector }}
      nodeSelector:
        {{- toYaml . | nindent 8 }}
      {{- end }}
      affinity:
        podAntiAffinity:
          preferredDuringSchedulingIgnoredDuringExecution:
            - podAffinityTerm:
                labelSelector:
                  matchLabels:
                    {{- include "cluster-gateway.providerSelectorLabels" . | nindent 20 }}
                topologyKey: kubernetes.io/hostname
              weight: 100
      {{- with $root.Values.tolerations }}
      tolerations:
        {{- toYaml . | nindent 8 }}
      {{- end }}
{{- if gt (int $v.replicas) 1 }}
---
apiVersion: policy/v1
kind: PodDisruptionBudget
metadata:
  name: {{ $name }}
  namespace: {{ $ns }}
  labels:
    {{- include "cluster-gateway.providerLabels" . | nindent 4 }}
spec:
  minAvailable: 1
  selector:
    matchLabels:
      {{- include "cluster-gateway.providerSelectorLabels" . | nindent 6 }}
{{- end }}
{{- if $root.Values.providers.networkPolicy.enabled }}
---
# Only cluster-gateway pods may reach the provider. The probes use the same
# port; they come from the kubelet on the pod's own node, which the common
# CNIs admit whatever the NetworkPolicy says.
#
# Enforcement needs a CNI that honors NetworkPolicy.
apiVersion: networking.k8s.io/v1
kind: NetworkPolicy
metadata:
  name: {{ $name }}
  namespace: {{ $ns }}
  labels:
    {{- include "cluster-gateway.providerLabels" . | nindent 4 }}
spec:
  podSelector:
    matchLabels:
      {{- include "cluster-gateway.providerSelectorLabels" . | nindent 6 }}
  policyTypes:
    - Ingress
    - Egress
  ingress:
    - from:
        - podSelector:
            matchLabels:
              {{- include "cluster-gateway.selectorLabels" $root | nindent 14 }}
      ports:
        - protocol: TCP
          port: 8443
  egress:
    - to:
        - namespaceSelector:
            matchLabels:
              kubernetes.io/metadata.name: kube-system
          podSelector:
            matchLabels:
              k8s-app: kube-dns
      ports:
        - protocol: UDP
          port: 53
        - protocol: TCP
          port: 53
    # The cloud API over HTTPS, and the Kubernetes API server for TokenReview.
    - ports:
        - protocol: TCP
          port: 443
        - protocol: TCP
          port: 6443
    {{- with .egress }}
    {{- . | nindent 4 }}
    {{- end }}
    {{- with $root.Values.providers.networkPolicy.extraEgress }}
    {{- toYaml . | nindent 4 }}
    {{- end }}
{{- end }}
{{- end -}}
