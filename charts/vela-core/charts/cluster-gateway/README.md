# cluster-gateway

Installs the cluster-gateway aggregated API server and, when enabled, the
cluster credential providers it calls.

```
helm install cluster-gateway charts/cluster-gateway -n <namespace>
```

With the default values the chart renders what it always has: the Deployment
`gateway-deployment`, the Service `gateway-service` and the ServiceAccount
`cluster-gateway`, reading cluster Secrets from the namespace
`open-cluster-management-credentials`. Everything below is opt-in.

## Use as a subchart

A parent chart can install cluster-gateway as a dependency. Set
`legacyNames: false` so that names follow the release (`<release>-cluster-gateway`,
`<release>-cluster-gateway-service`), and `secretNamespace: ""` to keep the
cluster Secrets in the release namespace. Every name value goes through `tpl`,
so `"{{ .Release.Name }}-..."` works as a value.

Set the image in the string form (`image`, `tag`, `imagePullPolicy`). A map
from a parent over the string default works, but Helm prints a "Not a table"
warning for it.

A Deployment's selector cannot change. A chart that takes over a Deployment
that already exists sets `selectorLabels` to the labels that Deployment has.

## Providers

A provider is a separate Deployment that holds a cloud identity and gives
cluster-gateway a short-lived credential, the endpoint and the CA of a cluster
whose Secret has the type `Provider`. See `providers/README.md` in the
repository.

```yaml
providers:
  aws:
    enabled: true
    allowedRoles:
      - arn:aws:iam::222222222222:role/vela-{cluster}
    serviceAccount:
      annotations:
        eks.amazonaws.com/role-arn: arn:aws:iam::111111111111:role/hub
```

Enabling a provider:

- turns on the `ClusterCredentialPlugins` feature gate of the gateway and
  gives the gateway what the gate needs: `list` on ConfigMaps in the secret
  namespace, and `create` on `serviceaccounts/token` for its own
  ServiceAccount;
- renders, for provider `<name>` (`<prefix>` is `cluster-gateway`, or the
  fullname when names follow the release):

| Object | Name |
|---|---|
| ServiceAccount, Deployment, Service (8443), PodDisruptionBudget | `<prefix>-provider-<name>` |
| ClusterRole and binding (`create` on `tokenreviews` only) | `<prefix>-provider-<name>:tokenreview` |
| Serving certificate Secret | `<prefix>-provider-<name>-tls` |
| Allowlist ConfigMap | `<prefix>-provider-<name>-config` |
| Registration ConfigMap, in the secret namespace | `cluster-credential-plugin-<name>` |
| NetworkPolicy, with `providers.networkPolicy.enabled` | `<prefix>-provider-<name>` |

The provider accepts calls only from the ServiceAccount the gateway pod runs
as, and only with a token whose audience is
`cluster-gateway.cluster.core.oam.dev/credential-plugin/<name>`.

**Allowlists are empty by default, which refuses everything.** In an entry
`{cluster}` stands for the name of the requesting cluster.

**The serving certificate.** Helm makes a CA and a certificate, valid ten
years, and reuses them on upgrade. `helm template`, `--dry-run` and GitOps
tools that render that way cannot read the cluster, so they make a new CA on
every render. With `providers.certManager.enabled` Helm makes only the CA and
cert-manager signs and renews the certificate; a provider reads its
certificate on every handshake, so a renewal needs no restart.

**The schema.** `files/<name>.cue` is a checked copy of
`providers/<name>/template.cue`. A Go test fails when they differ.

The `azure` and `gcp` providers are placeholders: they install and become
ready, and answer every credential request with a 503 that says so.

A provider that is not in this chart ships its own chart and registration.
Set `featureGate.clusterCredentialPlugins: true` to turn the gate on for it.

## TLS of the aggregated API

With `secureTLS.enabled` the gateway serves a certificate from a Secret and
the APIService verifies it. The certificate comes from:

- two hook Jobs (the default): one creates the Secret before the gateway
  starts, one writes its CA into the APIService after. They run as a
  ServiceAccount of their own that exists only during the hooks;
- or cert-manager, with `secureTLS.certManager.enabled`.

On upgrade a caBundle that is already valid is kept. An APIService that
exists in the cluster and was not made by Helm is left alone.

## Values

### Gateway

| Value | Default | |
|---|---|---|
| `image` | `oamdev/cluster-gateway` | The repository as a string, or a map with `repository`, `tag`, `pullPolicy`. |
| `tag` | `v<chart version>` | Tag when `image` is a string; fallback for `image.tag`. |
| `imagePullPolicy` | `IfNotPresent` | Fallback for `image.pullPolicy`. |
| `imageRegistry` | `""` | Prefix of every image of the chart. |
| `imagePullSecrets` | `[]` | |
| `replicas` | `1` | |
| `port` | `9443` | The port the gateway serves on, and the Service port. |
| `secretNamespace` | `open-cluster-management-credentials` | Where cluster Secrets and provider registrations live. Empty: the release namespace. |
| `createSecretNamespace` | `true` | Never created when it is the release namespace. |
| `legacyNames` | `true` | Keep the fixed names. `false`: `<release>-cluster-gateway`. |
| `nameOverride`, `fullnameOverride` | `""` | Either one also turns the fixed names off. `fullnameOverride` goes through `tpl`. |
| `deployment.name`, `service.name`, `serviceAccount.name` | `""` | Single names. Through `tpl`. |
| `deployment.containerName` | `gateway` | |
| `deployment.labels`, `deployment.annotations`, `deployment.strategy` | `{}` | |
| `selectorLabels` | `{}` | The labels that select the gateway pods. Through `tpl`. |
| `commonLabels` | `{}` | Added to every object of the gateway. |
| `service.portName` | `""` | Needed by a ServiceMonitor. |
| `serviceAccount.create` | `true` | `false`: run as an existing account, `serviceAccount.name` or `default`. |
| `serviceAccount.annotations` | `{}` | |
| `rbac.create` | `true` | Bind what the gateway needs to its ServiceAccount. |
| `proxyAccess.subjects` | `[]` | RBAC subjects that may use the proxy subresource. Through `tpl`. |
| `resources`, `podLabels`, `podAnnotations`, `podSecurityContext`, `securityContext`, `nodeSelector`, `tolerations`, `affinity` | empty | |
| `podAntiAffinity.enabled` | `false` | Prefer to spread the gateway pods over nodes. |
| `authorizationAlwaysAllowPaths` | `[]` | `--authorization-always-allow-paths`. |
| `extraArgs`, `extraVolumes`, `extraVolumeMounts` | `[]` | |
| `featureGate.healthiness`, `featureGate.secretCache`, `featureGate.clusterCredentialPlugins` | `false` | |
| `featureGates` | `{}` | Feature gates by name, merged over `featureGate.*`. |
| `secureTLS.enabled` | `false` | |
| `secureTLS.certPath` | `/etc/k8s-cluster-gateway-certs` | |
| `secureTLS.secretName` | `<prefix>-tls` | Through `tpl`. |
| `secureTLS.jobPatch.image.repository`, `.tag`, `.pullPolicy` | `oamdev/kube-webhook-certgen`, `v2.4.1`, `IfNotPresent` | The image that creates the certificate. |
| `secureTLS.certManager.enabled` | `false` | |
| `secureTLS.certManager.duration` | `8760h` | |
| `apiService.enabled` | `true` | |
| `proxyConfig.enabled` | `false` | Pass `--cluster-gateway-proxy-config`. Takes effect with the gate `ClientIdentityPenetration`. |
| `proxyConfig.name` | `<prefix>-proxy-config` | Through `tpl`. |
| `proxyConfig.clientIdentityExchanger` | `{rules: []}` | `spec.clientIdentityExchanger` of the configuration. |
| `serviceMonitor.enabled` | `false` | Needs the Prometheus operator CRDs and `service.portName`. |
| `serviceMonitor.additionalLabels`, `.interval`, `.scheme`, `.tlsConfig`, `.bearerTokenFile` | `{}`, `10s`, `https`, `{insecureSkipVerify: true}`, `""` | |
| `ocmIntegration.*` | off | Unchanged. |

### Providers

| Value | Default | |
|---|---|---|
| `providers.certManager.enabled` | `false` | Sign the serving certificates with cert-manager. |
| `providers.certManager.duration` | `2160h` | |
| `providers.networkPolicy.enabled` | `false` | Ingress only from gateway pods. Egress: DNS, 443, 6443, and the identity endpoint of the cloud. |
| `providers.networkPolicy.extraEgress` | `[]` | |
| `providers.<name>.enabled` | `false` | `<name>` is `aws`, `azure` or `gcp`. |
| `providers.<name>.image.repository` | `oamdev/cluster-gateway-provider-<name>` | |
| `providers.<name>.image.tag` | `v<chart version>` | |
| `providers.<name>.image.pullPolicy` | `IfNotPresent` | |
| `providers.<name>.replicas` | `2` | A PodDisruptionBudget is rendered above 1. |
| `providers.<name>.resources` | `{}` | |
| `providers.<name>.serviceAccount.annotations` | `{}` | The cloud identity: IRSA, Azure Workload Identity, GKE Workload Identity. |
| `providers.<name>.podLabels`, `.podAnnotations` | `{}` | Azure Workload Identity needs the pod label `azure.workload.identity/use: "true"`. |
| `providers.aws.allowedRoles` | `[]` | IAM role ARNs. |
| `providers.azure.allowedClusters` | `[]` | `<subscriptionId>/<resourceGroup>/<clusterName>`. |
| `providers.azure.allowedClientIds` | `[]` | Client IDs a cluster may choose. |
| `providers.azure.allowedTenantIds` | `[]` | Tenants a cluster may choose. |
| `providers.gcp.allowedClusters` | `[]` | `<projectId>/<location>/<clusterName>`. |
| `providers.gcp.allowedServiceAccounts` | `[]` | Service accounts a cluster may impersonate. |

`imageRegistry`, `imagePullSecrets`, `nodeSelector` and `tolerations` also
apply to the providers.

## What the gateway's ServiceAccount may do

| Where | What | Why |
|---|---|---|
| cluster | `create` on `tokenreviews`, `*` on `subjectaccessreviews` | Delegated authentication and authorization of its own API. |
| cluster | read `namespaces`, admission webhook and policy objects, `flowschemas`, `prioritylevelconfigurations` | The generic API server machinery. |
| cluster | read `managedclusters` | OCM integration. |
| `kube-system` | the `extension-apiserver-authentication-reader` Role | The request header CA of the aggregator. |
| secret namespace | `*` on `secrets` | Cluster Secrets, and the health annotations it writes on them. |
| secret namespace | `list` on `configmaps` (with the gate) | Provider registrations. |
| release namespace | `create` on `serviceaccounts/token` for itself (with the gate) | The token it presents to a provider. |

It needs no impersonation rights on the hub: identity penetration
impersonates on the managed cluster, with the credential of that cluster.
