# Cluster facts as context.clusterInfo

Describe the hub cluster once, and let crates, addons and definitions decide
from it what to install. The hub is the cluster where KubeVela itself runs.

The facts live in one Config, `cluster-info` in `vela-system`, made from the
ConfigTemplate of the same name that the vela-core chart installs. vela-core
reads its properties as `context.clusterInfo`:

| Reader | Where |
| --- | --- |
| Crates | `enabled` in `_crate.cue` and `_version.cue`, and `context.required` |
| Addons | `metadata.cue` scenarios and crate parameters, and the addon's templates |
| Definitions | Component, trait, policy and workflow step templates rendered for the hub |
| DefKit placement | The labels `vela def apply-module` matches placement against |

## Describing the hub

```shell
kubectl apply -f cluster-info.yaml
```

The template declares `clusterName`, `provider` and `region`, and an optional
`accountId`. A property it does not declare is refused, so a typo is caught
when the Config is applied. The properties are inline: a `cluster-info` Config
with `spec.propertiesFrom` is refused.

Only the Config named `cluster-info` is read. The facts describe the hub alone.

## Adding fields

A team adds its own fields with one ConfigTemplate labelled
`config.oam.dev/extends: cluster-info`, as in `extension.yaml`. Its
`parameter` is unified with the base's, and the Config is checked against
both. Only one such template may exist, it lives in `vela-system`, and it may
only add fields: one that declares a field of the base is refused. Its fields
read like the base's, `context.clusterInfo.galaxy`.

## Crates

`cloud-storage/` installs its `v1` line on AWS and its `v2` line on GCP:

```cue
// v1/_version.cue
apiVersion: "v1"
enabled:    context.clusterInfo.provider == "aws"
```

A term reading a fact the cluster does not set is false, as one reading an
unset parameter is, so on a cluster without a `cluster-info` Config neither
line installs. To fail instead, naming what is missing, list the facts in
`_crate.cue`:

```cue
context: required: ["provider", "region"]
```

```text
crate cloud-storage requires context fields [region] but they are not set
```

## Addons

A scenario may read `context.clusterInfo`, and nothing else of `context`. Its
example sets the facts it holds under, which `vela addon package` checks and
`vela def test` renders with:

```cue
scenarios: aws: {
	label:   "On AWS"
	when:    context.clusterInfo.provider == "aws"
	example: context: clusterInfo: provider: "aws"
}
crates: storage: parameters: region: context.clusterInfo.region
```

The addon's templates read `context.clusterInfo` too.

## Definitions

A template rendered for the hub reads the facts. One rendered for another
cluster, a component a topology policy places on a spoke, reads
`context.clusterInfo` empty, since the facts do not describe that cluster.
The fields are whatever the template declares, so read them with a default:

```cue
data: region: *context.clusterInfo.region | "unknown"
```

## When a change takes effect

When the `cluster-info` Config's properties change, vela-core restarts the
workflow of every Application with a `crate` or `addon` component, so its
crates and addons are decided again. A line the new facts turn off stays,
deprecated, while Applications use it. Other Applications pick up the facts on
their next workflow run, and an addon enabled with `vela addon enable` on its
next enable.

## Migrating from vela-cluster-identity

`vela def apply-module` no longer reads the `vela-cluster-identity` ConfigMap.
Placement matches the `cluster-info` Config's properties, each as a string;
one that is a struct or a list is not matched. Move the ConfigMap's keys into
the Config, adding an extension for any key the template does not declare,
then delete the ConfigMap:

```shell
kubectl get configmap vela-cluster-identity -n vela-system -o yaml
kubectl apply -f cluster-info.yaml
kubectl delete configmap vela-cluster-identity -n vela-system
```
