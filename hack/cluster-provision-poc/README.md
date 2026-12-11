# Cluster provisioning POC scripts

Bash scripts used to prove the Cluster KEP provisioning slices on real AWS (scratch hub `chub1`,
spoke `cpspoke1`). They are a lab notebook, not a product: hard-wired to one account, one VPC and
one operator, and they expect the kubeconfigs and the AWS session the comments name. Read `env.sh`
first and adjust it before running anything.

Order, by slice:

| Slice | Scripts | What they prove |
| --- | --- | --- |
| 1 provision | `02-iam.sh`, `01-image.sh`, `03-capi.sh`, `04-hub.sh`, `05-defs.sh`, `06-spoke.sh` | an EKS cluster from a SpokeCluster in mode provision, through CAPI |
| 1b harmony | `07-mode-harmony.sh` | connect, adopt and provision on one cluster, release and re-adopt |
| 2a bootstrap | `08-chart.sh`, `09-bootstrap-defs.sh`, `10-bootstrap.sh`, `11-bootstrap-proof.sh`, `12-spoke-flux-identity.sh` | Flux and vela-core on the spoke from a plane, repair and version bump |
| 2b dispatch | `16-spoke-access.sh`, `13-planes-clusterinit.sh`, `14-dispatch.sh`, `15-dispatch-proof.sh` | blueprint revisions shipped to the spoke, rendered by the spoke's own vela-core, hub-down self-heal |
| 2c one Application | `22-oam-defs.sh`, `25-watch-one-app.sh`, `23-scenario4-trait.sh` (patch needs fixing), `24-scenario6-release-restore.sh` | one authorable Application per SpokeCluster with CUE workflow steps |
| cleanup | `99-teardown.sh --yes` | everything above removed in dependency order; follow with a tag sweep |

`backup.sh` pushes the branch; `00-status.sh` prints the live state. Logs and generated manifests
were written to an `out/` directory that is not committed.

## Retarget of 2026-12-11: hub `chub`, credential provider, branch `poc/cluster-provision-cc`

The scripts now run against `atmos-scratch-chub`, the hub that carries the Connect review build
(kubevela#7918, cluster-gateway#224) and the AWS credential provider, from the branch
`poc/cluster-provision-cc` (this POC squashed onto `feat/cluster-connect`). What changed:

- `env.sh`: hub, VPC, subnets, Kubernetes 1.36, credentials from `~/.dev/aws.env`, the merged
  kubeconfig and values files of `/workspaces/oam/cluster-connect-rebuild`, image repository
  `tenant-gokarna-cc/vela-core`.
- `manifests/`: the SpokeCluster uses `credential.type: credentialProvider` (`name: aws`,
  `identity: podIdentity`). The typed `aws` arm is gone from the API.
- `02-iam.sh`: the spoke role trusts the two Connect hub roles (`tenant-gokarna-cc-hub-podid`,
  `-irsa`) with the provider's external ID and the session tag `vela-cluster=cpspoke1`; both hub
  roles get the inline policy `assume-cp-spoke-roles`. The spoke role must also be in the
  provider's `allowedRoles` (`cluster-connect-rebuild/work/provider-values.yaml`, then
  `helm upgrade credential-provider-aws`).
- `04-hub.sh`: no Pod Identity association for vela-cluster-core; the upgrade keeps the Connect
  values file and only changes the vela-core image; it asserts cluster-core has no `AWS_*` env.
- `01-image.sh`: cross-compiles and layers the binaries on the previous ECR image (Docker Hub is
  unreachable from this daemon); also builds the `vela` CLI into `$BIN`.
- `eks-capi.cue`: `accessEntries[0].username` is now set to the value EKS would default to, so
  CAPA v2.13.1 stops recreating the entry every reconcile (the 2026-10-13 flap).

Run order on resume (nothing has been run yet after the retarget): `02-iam.sh`, provider values
upgrade, `01-image.sh`, `03-capi.sh` (jsPolicies on `chub` to Warn first), `04-hub.sh`, `05-defs.sh`,
`06-spoke.sh`, then 07 and the later slices as in the table above.

### One blueprintRef per SpokeCluster (2026-12-11)

`spec.infraProvisioning` is gone. A SpokeCluster names one blueprint in `spec.blueprintRef`. The
blueprint has two lists: `clusterProvisioning`, the hub-side planes run in list order before the spoke
exists (the CAPA plane, later the runtime plane), and `planes`, the spoke-side planes dispatched
once Connected. `05-defs.sh` creates `<spoke>-platform` with the cluster provisioning arm only;
`13-planes-clusterinit.sh` re-applies the same blueprint with the spoke planes added. `07-mode-harmony.sh`
patches only `spec.mode`. `24-scenario6-release-restore.sh` is outdated: an adopt SpokeCluster can no
longer clear `blueprintRef`.
