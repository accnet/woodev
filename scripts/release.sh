#!/usr/bin/env bash
set -euo pipefail

# Build reproducible single-binary WooDev releases for linux/amd64 and linux/arm64.
VERSION="${WOODEV_VERSION:-${VERSION:-v1.0.0}}"
COMMIT="${COMMIT:-$(git rev-parse --short HEAD 2>/dev/null || echo dev)}"
BUILD_DATE="${BUILD_DATE:-$(date -u +%Y-%m-%dT%H:%M:%SZ)}"
DIST_DIR="${DIST_DIR:-$(pwd)/dist}"

mkdir -p "$DIST_DIR"

echo "==> Generating templ views and Tailwind CSS..."
./scripts/ci-local.sh generate
./scripts/ci-local.sh css

LDFLAGS="-s -w -X main.version=${VERSION} -X main.commit=${COMMIT} -X main.date=${BUILD_DATE}"

for ARCH in amd64 arm64; do
  OUT="${DIST_DIR}/woodev-${VERSION}-linux-${ARCH}"
  echo "==> Building linux/${ARCH} -> ${OUT}"
  CGO_ENABLED=0 GOOS=linux GOARCH="${ARCH}" \
    go build -trimpath -buildvcs=false -ldflags "${LDFLAGS}" -o "${OUT}" ./cmd/woodev
done

echo "==> Writing SHA256SUMS..."
(
  cd "$DIST_DIR"
  sha256sum "woodev-${VERSION}-linux-amd64" "woodev-${VERSION}-linux-arm64" > SHA256SUMS
  sha256sum -c SHA256SUMS
)

echo "==> Release artifacts ready in ${DIST_DIR}:"
ls -lh "${DIST_DIR}"
