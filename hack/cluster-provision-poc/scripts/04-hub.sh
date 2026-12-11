#!/usr/bin/env bash
# Upgrade vela-core on the hub to the POC image. Helm does not upgrade CRDs from crds/, so the
# ClusterPlane, ClusterBlueprint, revision, Cluster and SpokeCluster CRDs are applied first.
#
# The hub keeps the Connect rebuild's values (gateway image, credentialProviders.enabled) from
# $CC/work/vela-core-values.yaml; only the vela-core image changes. vela-cluster-core gets no AWS
# identity: the credential provider holds the hub roles, so this script creates no Pod Identity
# association and asserts that the cluster-core pods carry no AWS_* variables.
set -euo pipefail
source "$(dirname "$0")/env.sh"
TAG=dev-$(git -C $WORKTREE rev-parse --short=9 HEAD)
VALUES=$CC/work/vela-core-values.yaml
[ -f "$VALUES" ] || { echo "missing $VALUES (the Connect rebuild values file)"; exit 1; }

kubectl --kubeconfig $HUB_KC apply --server-side --force-conflicts -f $WORKTREE/charts/vela-core/crds/ 2>&1 | grep -v Warning
cd $WORKTREE
HELM_LOG="$OUT/helm-upgrade-$TAG.log"
if ! helm --kubeconfig $HUB_KC upgrade --install vela-core charts/vela-core --namespace $NS --create-namespace \
  -f $VALUES --set image.repository=$ECR/$REPO --set image.tag=$TAG --set image.pullPolicy=IfNotPresent \
  --force-conflicts --wait --wait-for-jobs --timeout 12m >"$HELM_LOG" 2>&1; then
  echo "helm upgrade FAILED, last lines of $HELM_LOG:"; grep -v 'warnings.go' "$HELM_LOG" | tail -5; exit 1
fi
grep -E '^(Release|STATUS|REVISION)' "$HELM_LOG" || true
kubectl --kubeconfig $HUB_KC rollout status deploy/vela-core-cluster-core -n $NS --timeout=5m
aws_env=$(kubectl --kubeconfig $HUB_KC get pods -n $NS -l controller.oam.dev/name=vela-cluster-core -o json | jq -c '[.items[].spec.containers[].env[]?.name | select(startswith("AWS_"))]')
[ "$aws_env" = "[]" ] && echo "cluster-core has no AWS identity (expected)" || { echo "cluster-core carries AWS env $aws_env; the design gives it none"; exit 1; }
kubectl --kubeconfig $HUB_KC get crd clusterblueprints.core.oam.dev clusterplanes.core.oam.dev clusterblueprintrevisions.core.oam.dev clusterplanerevisions.core.oam.dev clusters.core.oam.dev -o name
kubectl --kubeconfig $HUB_KC get spokeclusters.core.oam.dev -n $NS
echo "REGISTER (modification): helm release vela-core on $HUB now at $ECR/$REPO:$TAG (the Connect spokes cspoke1, cspoke2, vistest must stay Connected)"
