#!/usr/bin/env bash
# Refreshes the vendored copy of the cluster-gateway chart that the vela-core chart
# installs as a subchart (charts/vela-core/charts/cluster-gateway).
#
# The copy exists for the proof of concept only, so that helm template and helm install
# work with no network. A release must name a published chart version in
# charts/vela-core/Chart.yaml instead of shipping the copy.
#
# Usage: hack/charts/sync-cluster-gateway-chart.sh <path to a cluster-gateway checkout>
set -euo pipefail

if [[ $# -ne 1 ]]; then
  echo "usage: $0 <path to a cluster-gateway checkout>" >&2
  exit 2
fi

src="$1/charts/cluster-gateway"
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
dst="${root}/charts/vela-core/charts/cluster-gateway"

if [[ ! -f "${src}/Chart.yaml" ]]; then
  echo "no chart at ${src}" >&2
  exit 1
fi

rm -rf "${dst}"
mkdir -p "$(dirname "${dst}")"
cp -R "${src}" "${dst}"

version="$(awk '/^version:/ {print $2}' "${dst}/Chart.yaml")"
declared="$(awk '/- name: cluster-gateway/ {found=1} found && /version:/ {print $2; exit}' "${root}/charts/vela-core/Chart.yaml")"
echo "synced cluster-gateway chart ${version} into ${dst}"
if [[ "${version}" != "${declared}" ]]; then
  echo "charts/vela-core/Chart.yaml declares cluster-gateway ${declared}; update it to ${version}" >&2
  exit 1
fi
