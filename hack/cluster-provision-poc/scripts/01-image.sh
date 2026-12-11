#!/usr/bin/env bash
# Build vela-core (manager + cluster-manager) for amd64 from WORKTREE and push it to ECR, plus the
# vela CLI for this workstation. Docker Hub is not reachable from this Docker daemon (corporate TLS
# proxy), so the binaries are cross-compiled here and layered on BASE_IMAGE, the previous vela-core
# image from ECR, which already carries alpine, ca-certificates, bash and expat. Same approach as
# /workspaces/oam/cluster-connect-rebuild/work/build-images.sh.
set -euo pipefail
source "$(dirname "$0")/env.sh"
TAG=dev-$(git -C $WORKTREE rev-parse --short=9 HEAD)

LDF="-s -w -X github.com/oam-dev/kubevela/version.VelaVersion=$TAG -X github.com/oam-dev/kubevela/version.GitRevision=git-${TAG#dev-}"
echo "[$(date -u +%T)] vela CLI -> $BIN/vela"
(cd $WORKTREE && GOMAXPROCS=4 GOFLAGS=-p=2 go build -ldflags "$LDF" -o $BIN/vela ./references/cmd/cli/main.go)

if aws ecr describe-images --repository-name $REPO --region $REGION --image-ids imageTag=$TAG >/dev/null 2>&1; then
  echo "$ECR/$REPO:$TAG already in ECR"; exit 0
fi

B=$(mktemp -d)
echo "[$(date -u +%T)] manager, cluster-manager (linux/amd64)"
(cd $WORKTREE && GOMAXPROCS=4 GOFLAGS=-p=2 CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags "$LDF" -o $B/manager cmd/core/main.go)
(cd $WORKTREE && GOMAXPROCS=4 GOFLAGS=-p=2 CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags "$LDF" -o $B/cluster-manager cmd/cluster-core/main.go)
cp $WORKTREE/entrypoint.sh $B/
cat > $B/Dockerfile <<EOF
ARG BASE
FROM \${BASE}
COPY manager /usr/local/bin/manager
COPY cluster-manager /usr/local/bin/cluster-manager
COPY entrypoint.sh /usr/local/bin/entrypoint.sh
WORKDIR /
ENTRYPOINT ["entrypoint.sh"]
CMD ["manager"]
EOF
aws ecr get-login-password --region $REGION | docker login --username AWS --password-stdin $ECR >/dev/null
echo "[$(date -u +%T)] docker build on $BASE_IMAGE -> $ECR/$REPO:$TAG"
docker buildx build --push --platform linux/amd64 --provenance=false --build-arg BASE=$BASE_IMAGE -t $ECR/$REPO:$TAG $B >$OUT/image-$TAG.log 2>&1 || { tail -20 $OUT/image-$TAG.log; exit 1; }
rm -rf $B
aws ecr describe-images --repository-name $REPO --region $REGION --image-ids imageTag=$TAG --query 'imageDetails[0].[imageTags[0],imagePushedAt]' --output text
echo "REGISTER: ECR image $REPO:$TAG"
