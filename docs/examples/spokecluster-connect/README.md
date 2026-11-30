# SpokeCluster examples

Generated 2026-08-11 against `feat/cluster-kep-infrastructure` @ `e4f581f34`.

## One form for every credential

Every credential is written the same way: `type: provider`, a provider name, and that provider's config.

```yaml
spec:
  credential:
    type: provider
    provider:
      name: kubeconfig          # or aws, or any registered provider
      config:
        secretRef: {name: spoke-a-kubeconfig}
```

| `provider.name` | Who resolves it | `config` | What is stored on the hub |
|---|---|---|---|
| `kubeconfig` | vela-cluster-core. Built in: no pod, no registration. The name is reserved. | `secretRef` with `name`, and optional `namespace` and `key` | A static gateway Secret with the credential from the kubeconfig |
| `aws`, or any other name | A credential provider pod that cluster-gateway calls | Whatever the provider's schema defines | A gateway Secret with the provider name and the config. No credential. |

The typed arms are aliases of this form and behave identically. Existing objects keep working and are not rewritten.

| Typed arm | Same as |
|---|---|
| `type: kubeconfig` with `kubeconfig.secretRef` | provider `kubeconfig` with `config.secretRef` |
| `type: aws` with `aws.{clusterName, region, roleArn, externalId}` | provider `aws` with the same four fields in `config` (`authMode` is not passed on) |

Two differences are worth knowing. The admission webhook fills in `secretRef.key: kubeconfig` on the typed arm only; in the generic form a missing key is read as `kubeconfig` without being written back. And `kubectl get spokeclusters -o wide` shows `spec.credential.type` in its AUTH column, so a generic spoke reads `provider` there; `vela cluster spokes list` and `show` print the provider name.

## The thing to understand first: there are two Secrets

They are easy to conflate and they have opposite ownership.

| | Credential Secret | Gateway Secret |
|---|---|---|
| Who creates it | You, or `vela cluster spokes create` | The controller |
| Where | The SpokeCluster's own namespace (`secretRef.namespace` must match if set) | Always `vela-system` |
| Name | Whatever you choose | Same as the SpokeCluster's name |
| Contents | A kubeconfig under key `kubeconfig` | `endpoint`, `ca.crt`, and either `token` or `tls.crt`/`tls.key` |
| Applies to | Provider `kubeconfig` only (either spelling) | Every credential |
| Example file | `00-credential-secret-kubeconfig.yaml` | `99-gateway-secret-reference.yaml` (reference only, do not apply) |

You create the kubeconfig Secret yourself, and only for provider `kubeconfig`. That Secret is the input, not the cluster-gateway registration. The controller reads your Secret, materializes the credential, and writes a second Secret in `vela-system` that cluster-gateway actually consumes. That output Secret is deliberately bit-compatible with what `vela cluster join` writes, so existing consumers cannot tell the two apart.

For every other provider you create **no Secret at all**, and the hub stores no credential. The SpokeCluster names a credential provider (`provider.name`, for example `aws`) and gives it a free-form `provider.config`. The controller writes a gateway Secret that holds only that name and config (labels `cluster.core.oam.dev/cluster-credential-type: Provider` and `cluster.core.oam.dev/cluster-endpoint-type: Const`; `vela cluster list` shows `Const` in its ENDPOINT column for such a spoke, the real endpoint is in `status.clusterInfo.apiServerEndpoint`). cluster-gateway asks the provider for the endpoint, the CA and a short-lived credential when it proxies a request, and keeps the answer in memory. For AWS the provider assumes the per-cluster role, calls `eks:DescribeCluster`, and mints an EKS bearer token; the AWS identity (Pod Identity or IRSA) is bound to the provider's ServiceAccount, not to vela-cluster-core. cluster-gateway and its providers are installed by the cluster-gateway chart, which the vela-core chart includes as a subchart. Install the provider with `cluster-gateway.providers.aws.enabled=true` and list the roles it may assume under `cluster-gateway.providers.aws.allowedRoles`.

For these providers `config` is checked at admission against the CUE schema in the provider's registration ConfigMap (label `cluster.core.oam.dev/cluster-credential-plugin: <name>`), and by the provider on every request. When the provider is not registered the SpokeCluster is admitted with a warning and reports `CredentialValid=False` with reason `ProviderNotRegistered` until it is. The other reasons a provider spoke can report are `FeatureDisabled`, `ProviderIncompatible`, `ProviderUnavailable`, `AccessDenied` and `ConfigInvalid`.

For provider `kubeconfig` there is no registration and no CUE schema: the webhook checks `config.secretRef` itself, with the rules of the typed arm (a name, a same-namespace reference, no other keys).

In the typed `aws` arm `authMode` is not passed on: the provider's own identity decides it.

## What the kubeconfig must look like

The provider is stricter than `kubectl`. From `pkg/spokecluster/credential/kubeconfig.go`:

- The `current-context` is used. It must exist, and its cluster and user must resolve.
- `certificate-authority-data` must be **inline**. A file-path `certificate-authority` is rejected, because the path refers to the machine that produced the kubeconfig, not the hub controller.
- Auth must be an **embedded** `token`, or an embedded `client-certificate-data` plus `client-key-data`. A user with an `exec` block is rejected, also when it has an embedded token or certificate next to it, and so is a pasted EKS token (prefix `k8s-aws-v1.`), which nothing can renew. When the exec command is `aws`, `aws-iam-authenticator`, `gke-gcloud-auth-plugin` or `kubelogin`, the error names the provider to use instead. File-path credentials are rejected.
- `tls-server-name`, if set, must equal the endpoint host (case-insensitive). cluster-gateway always derives the verified ServerName from the endpoint, so a differing value is rejected at registration rather than producing a spoke that registers and then fails every handshake.
- The cluster `server` must be `https` and must not target hub-internal DNS (`*.svc`, `*.cluster.local`, `kubernetes.default…`) or cloud metadata/link-local addresses (`169.254.0.0/16`, loopback, Azure `168.63.129.16`, AWS IMDS IPv6). RFC1918 endpoints (for example k3d Docker IPs) and public cloud API hostnames (for example `*.eks.amazonaws.com`) are allowed by default; set `clusterCore.spokeEndpoint.denyPrivate=true` to also refuse RFC1918/CGNAT. DNS is re-checked on every reconcile (including credential-cache hits); if it later resolves into a blocked range the controller revokes the gateway Secret. A short window remains between that revoke and cluster-gateway's next dial, because the gateway has no dial-time denylist.
- `insecure-skip-tls-verify: true` is rejected. cluster-gateway treats a missing `ca.crt` as skip-verify, so connect requires inline `certificate-authority-data` and refuses to drop the trust anchor.
- A kubeconfig with neither `certificate-authority-data` nor a usable CA path is likewise rejected (file-path CAs are already refused separately).
- Prefer a cloud provider such as `aws` (short-lived credentials, nothing stored) over a static kubeconfig. When a kubeconfig is unavoidable, use a projected ServiceAccount token or a short-lived client cert. The provider reads JWT `exp` and client-cert `NotAfter` and sets `NextRefresh` two minutes earlier so a rotated source Secret is re-read before the credential dies. If the credential is already inside that lead window, `NextRefresh` is the hard expiry so a long probe interval cannot outlive the token. If it is already expired, `NextRefresh` stays unset and the next pass follows the probe interval instead of a 5s rematerialize loop. Opaque long-lived tokens still rematerialize every pass.
- Bind only the Role in `09-spoke-least-privilege-rbac.yaml` on the spoke. Do not use cluster-admin kubeconfigs.

## Files

| File | What it shows |
|---|---|
| `spokecluster-provider-kubeconfig.yaml` | Kubeconfig spoke in the primary form: provider `kubeconfig` |
| `spokecluster-provider-aws.yaml` | EKS spoke in the primary form: provider `aws` |
| `00-credential-secret-kubeconfig.yaml` | The input Secret you create by hand |
| `01-spokecluster-kubeconfig-minimal.yaml` | Smallest valid SpokeCluster (typed `kubeconfig` alias) |
| `02-spokecluster-kubeconfig-full.yaml` | Every optional field set explicitly (typed `kubeconfig` alias) |
| `03-spokecluster-aws-podidentity.yaml` | EKS via Pod Identity (typed `aws` alias) |
| `04-spokecluster-aws-irsa.yaml` | Same, IRSA variant (typed `aws` alias) |
| `spokecluster-provider-test-k3d.yaml` | k3d spoke through the test provider. Tests only |
| `05-spokecluster-tenant-namespace.yaml` | `detach` outside `vela-system` |
| `06-spokecluster-orphan.yaml` | `deletionPolicy: orphan` |
| `07-spokecluster-phase2-stubs.yaml` | `blueprintRef` / `rolloutStrategyRef` accepted and ignored; `infraProvisioning` is webhook-denied (see 08) |
| `08-invalid-examples.yaml` | Cases that should be rejected, with the expected error |
| `spokecluster-azure.yaml` | AKS shape. Do not apply: webhook rejects `type: azure` |
| `spokecluster-gcp.yaml` | GKE shape. Do not apply: webhook rejects `type: gcp` |
| `09-spoke-least-privilege-rbac.yaml` | Spoke-side ServiceAccount, ClusterRole, and binding for connect probes (not cluster-admin) |
| `10-networkpolicy.yaml` | Hub NetworkPolicy example for cluster-core (webhook, metrics, egress via cluster-gateway). The chart renders the same policy with `clusterCore.networkPolicy.enabled=true` (off by default); keep this file as a hand-apply reference |
| `99-gateway-secret-reference.yaml` | What the controller produces, for reading only |

## Applying them

The feature gate must be on, or nothing reconciles and status stays empty. The SpokeCluster admission webhook is enabled by default whenever the gate is on (`clusterCore.webhook.enabled=true`); set it to `false` only if you intentionally want CRD-schema-only admission. `clusterCore.replicaCount` defaults to `2` with required hostname pod anti-affinity (and soft zone topology spread) plus a PodDisruptionBudget so the webhook and leader-elected controller survive a node drain. That needs a second node for both pods to become Ready; use `--set clusterCore.replicaCount=1` on single-node sandboxes if you need a lighter footprint:

```
helm install vela-core charts/vela-core -n vela-system --create-namespace \
  --set featureGates.enableClusterInfrastructure=true
```

For production, prefer cert-manager so the validating webhook can use `failurePolicy: Fail` from the first apply (job-patch installs briefly with `Ignore` until the patch Job rewrites the CA and policy):

```
helm install vela-core charts/vela-core -n vela-system --create-namespace \
  --set featureGates.enableClusterInfrastructure=true \
  --set admissionWebhooks.certManager.enabled=true
```

Note the gate does **not** control whether the CRD exists. Helm applies `crds/` unconditionally, so `kubectl get spokeclusters` works either way; with the gate off the objects simply never get a status.

`clusterCore.networkPolicy.enabled` defaults to `false`. When on, the policy opens the webhook port as to-source (API server IPs vary), restricts `/metrics` to Prometheus, and lets cluster-core egress to DNS, the API server and cluster-gateway. vela-cluster-core calls no cloud API. Credential providers have a policy of their own, rendered by the cluster-gateway subchart with `cluster-gateway.providers.networkPolicy.enabled=true`: ingress from cluster-gateway pods only, egress to DNS, HTTPS (STS, EKS, the API server for TokenReview) and the identity endpoint of the cloud. It does not lock cluster-gateway ingress; the aggregated APIService and vela-core also dial it. Turn it on once the egress rules match your environment, or apply `10-networkpolicy.yaml` by hand as a reference.

Tenant-namespace kubeconfig Secrets are read with an uncached API Get. Rotating a source Secret outside the gateway namespace does not fire the gateway-ns Secret informer; the next probe interval rematerializes. Prefer short-lived tokens (a cloud provider such as `aws`, or projected ServiceAccount tokens) so a rotate is picked up within one probe. For multi-tenant hubs that should not grant cluster-wide `secrets get`, set `clusterCore.kubeconfigSecretNamespaces` to the tenant namespaces that may hold kubeconfig Secrets (the release namespace already has secrets get via the gateway Role); that drops the ClusterRole `secrets get` and installs Role/RoleBinding gets only in those listed namespaces.

Job-patch webhook bootstrap still ships `failurePolicy: Ignore` until the patch Job rewrites the CA. Prefer `admissionWebhooks.certManager.enabled=true` in production so Fail is present from the first apply. CEL on the CRD and the controller's SpecInvalid re-check remain the backstops during that window.

## CLI

Prefer `vela cluster spokes` over `vela cluster join` for new clusters.

```
vela cluster spokes create my-spoke --kubeconfig ./spoke.kubeconfig
vela cluster spokes create prod-east --aws --aws-region us-west-2 \
  --aws-role-arn arn:aws:iam::111122223333:role/spokecluster-prod-east \
  --aws-external-id us-west-2/111122223333/hub-cluster/vela-system/kubevela-cluster-gateway-provider-aws
vela cluster spokes list
vela cluster spokes list -A          # every namespace, needs cluster-wide list permission
vela cluster spokes show my-spoke
vela cluster spokes detach my-spoke
```

Every verb works in `vela-system` unless `-n` says otherwise. `list` is the only one that can
span namespaces, with `-A`; it needs cluster-wide list permission on spokeclusters, so a
namespace-scoped caller should use `-n` instead.

`create` writes the typed arms (`type: kubeconfig`, `type: aws`), which are aliases of provider `kubeconfig` and provider `aws`. `create --kubeconfig` writes a Secret (`<name>-kubeconfig` by default, or `--secret`) and a SpokeCluster. `create --aws` writes no Secret; pass `--aws-region`, `--aws-role-arn`, and `--aws-external-id` (optional `--aws-cluster-name`, `--aws-auth-mode`). `detach` deletes the SpokeCluster; the controller then removes the gateway Secret unless `deletionPolicy` is `orphan`. A kubeconfig source Secret is left in place. Use `--secret existing-name` when the kubeconfig Secret already exists.

SpokeCluster `metadata.name` must be unique cluster-wide (the gateway Secret is keyed by that name). Admission also refuses a SpokeCluster whose `roleArn` is already used by another SpokeCluster of the same provider, in either spelling (`spec.credential.aws.roleArn` or `roleArn` in `provider.config`), so one tenant cannot name the role of another tenant's spoke. The check reads only the `roleArn` field of the config; a provider that names its identity differently is not covered by it. The second control is the provider's allowlist (`cluster-gateway.providers.aws.allowedRoles`): a role that is not on it is refused by the provider. An entry with a `{cluster}` placeholder, for example `arn:aws:iam::222222222222:role/vela-{cluster}`, binds each role to the spoke of that name. Each role's trust policy should demand the provider's hub identity plus `sts:ExternalId`. Prefer platform-admin creation of AWS SpokeClusters rather than letting arbitrary tenants pick arbitrary role ARNs.

## Migrating from `vela cluster join`

`vela cluster join` writes the gateway Secret itself. A SpokeCluster with the same name is refused: the controller will not adopt a Secret it did not create.

To convert a joined cluster:

1. `vela cluster detach <name>` (this drops the join registration)
2. `vela cluster spokes create <name> --kubeconfig ./spoke.kubeconfig`

Or keep the join registration and create a SpokeCluster under a different name. Existing join clusters keep working without any change.
