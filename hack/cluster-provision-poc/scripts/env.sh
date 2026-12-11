# Shared settings for the provisioning POC. Sourced by every script here.
#
# Retargeted 2026-12-11 from chub1 (feat/cluster-kep-infrastructure) to chub, the hub that runs the
# Connect review build from feat/cluster-connect (kubevela#7918, cluster-gateway#224) plus the AWS
# credential provider. The provisioned spoke registers through the credentialProvider arm, so
# vela-cluster-core holds no AWS identity any more: the provider's two hub roles assume the spoke role.
source ~/.dev/aws.env                   # the scratch-chub Atmos session; the user refreshes this file
unset AWS_PROFILE                       # an empty AWS_PROFILE breaks aws and kubectl exec auth here

ACCT=776719623202
REGION=us-west-2
HUB=atmos-scratch-chub
NS=vela-system
PROVIDER_SA=credential-provider-aws     # the ServiceAccount of the AWS credential provider on the hub
HUB_ROLE_PODID=tenant-gokarna-cc-hub-podid   # the Connect hub roles (Pod Identity and IRSA); each gets one more inline policy
HUB_ROLE_IRSA=tenant-gokarna-cc-hub-irsa
EXTERNAL_ID="${REGION}/${ACCT}/${HUB}/${NS}/${PROVIDER_SA}"   # always ${ACCT}: zsh mangles $ACCT:role

PREFIX=tenant-gokarna-cp
ECR=${ACCT}.dkr.ecr.${REGION}.amazonaws.com
ECR_PREFIX=tenant-gokarna-cc            # the Connect rebuild's repositories; the POC image goes next to its vela-core tags
REPO=${ECR_PREFIX}/vela-core
BASE_IMAGE=${ECR}/${REPO}:dev-9d3936612   # runtime base for 01-image.sh (Docker Hub is unreachable from this daemon)
CAPA_ROLE=${PREFIX}-capa-controller
CP_ROLE=${PREFIX}-eks-controlplane
NODE_ROLE=${PREFIX}-eks-nodes
SPOKE=cpspoke1
EKS_NAME=${PREFIX}-${SPOKE}
SPOKE_ROLE=${PREFIX}-spoke-${SPOKE}
VPC=vpc-0ba6a0aba7931b36c                 # chub VPC, CIDR 10.0.0.0/20 (checked 2026-12-11)
SUBNETS="subnet-0cbae46a6003f111d subnet-000c4f051ad00c5d0 subnet-0f4b63bd42d1640f7"   # chub private-subnet-{0,1,2} (2a,2b,2c)
K8S_VERSION=1.36
TAGS="Key=purpose,Value=cluster-provision-poc Key=owner,Value=aykumar"
TAG_MAP="purpose=cluster-provision-poc,owner=aykumar"

CAPI_VERSION=v1.14.3
CAPA_VERSION=v2.13.1
CAPA_NS=capa-system
CAPA_SA=capa-controller-manager

CC=/workspaces/oam/cluster-connect-rebuild           # the Connect rebuild: values files, merged kubeconfig, vela CLI
WORKTREE=/workspaces/oam/cluster-provision-rebase    # branch poc/cluster-provision-cc (POC on feat/cluster-connect)
KV_CLONE=$WORKTREE
POC=/workspaces/oam/cluster-provision-poc
OUT=$POC/out; mkdir -p "$OUT"
HUB_KC=$CC/work/kc.yaml                              # contexts hub, spoke1, spoke2, vistest; current-context hub
ARCH=$(uname -m | sed 's/x86_64/amd64/; s/aarch64/arm64/')
BIN=/tmp/cp-bin; mkdir -p $BIN
VELA=${VELA:-$CC/bin/vela}                           # any vela with `def apply`; 01-image.sh rebuilds it from WORKTREE
