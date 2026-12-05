#!/usr/bin/env bash
# Zero-dependency task runner mirroring Makefile targets (works even when GNU make is not installed).
set -euo pipefail

export PATH="${HOME}/.local/bin:${HOME}/.local/go/bin:${PATH}"

VERSION="${VERSION:-$(git describe --tags --always --dirty 2>/dev/null || echo '0.1.0-dev')}"
COMMIT="${COMMIT:-$(git rev-parse --short HEAD 2>/dev/null || echo 'dev')}"
DATE="${DATE:-$(date -u +%Y-%m-%dT%H:%M:%SZ)}"
LDFLAGS="-s -w -X main.version=${VERSION} -X main.commit=${COMMIT} -X main.date=${DATE}"

cmd="${1:-ci}"
shift || true

do_generate() { templ generate; }
do_css()      { tailwindcss -i web/css/input.css -o web/assets/app.css --minify; }
do_build()    { do_generate; do_css; mkdir -p bin; CGO_ENABLED=0 go build -trimpath -ldflags "${LDFLAGS}" -o bin/woodev ./cmd/woodev; }
do_lint()     { do_generate; do_css; golangci-lint run ./...; }
do_test()     {
  do_generate; do_css
  local args=("$@")
  if [[ ${#args[@]} -eq 0 ]]; then args=("./..."); fi
  if command -v gcc >/dev/null 2>&1; then
    go test -timeout 60s -race "${args[@]}"
  else
    echo "[WARN] gcc not found on host; running go test without -race (install gcc for race detector)." >&2
    CGO_ENABLED=0 go test -timeout 60s "${args[@]}"
  fi
}
do_test_int() {
  do_generate; do_css
  local args=("$@")
  if [[ ${#args[@]} -eq 0 ]]; then args=("./..."); fi
  if command -v gcc >/dev/null 2>&1; then
    go test -tags=integration -race -v "${args[@]}"
  else
    CGO_ENABLED=0 go test -tags=integration -v "${args[@]}"
  fi
}
do_e2e() {
  do_build
  local pw_bin="./e2e/node_modules/.bin/playwright"
  local node_path=""
  if [[ ! -x "${pw_bin}" && -x "/home/accnet/woodev/e2e/node_modules/.bin/playwright" ]]; then
    pw_bin="/home/accnet/woodev/e2e/node_modules/.bin/playwright"
    node_path="/home/accnet/woodev/e2e/node_modules"
  fi
  (cd e2e && NODE_PATH="${node_path}" "${pw_bin}" test "$@")
}
do_ci()       {
  echo "=== [1/4] Codegen & CSS ==="
  do_generate; do_css
  echo "=== [2/4] Lint (golangci-lint + depguard) ==="
  golangci-lint run ./...
  echo "=== [3/4] Unit & Import-Graph Tests ==="
  do_test
  echo "=== [4/4] Reproducible Build Check ==="
  do_build
  H1="$(./bin/woodev version)"
  do_build
  H2="$(./bin/woodev version)"
  echo "  Build 1: ${H1}"
  echo "  Build 2: ${H2}"
  A1="$(echo "${H1}" | sed -n 's/.*assets=\([a-f0-9]*\).*/\1/p')"
  A2="$(echo "${H2}" | sed -n 's/.*assets=\([a-f0-9]*\).*/\1/p')"
  if [[ -z "${A1}" || "${A1}" != "${A2}" ]]; then
    echo "[FAIL] Asset hash mismatch across builds: '${A1}' != '${A2}'" >&2
    exit 1
  fi
  echo "[OK] Local CI passed (assets=${A1})."
}

case "${cmd}" in
  generate)         do_generate ;;
  css)              do_css ;;
  build)            do_build ;;
  lint)             do_lint ;;
  test)             do_test "$@" ;;
  test-integration) do_test_int "$@" ;;
  e2e)              do_e2e "$@" ;;
  ci)               do_ci ;;
  *)                echo "Usage: $0 {generate|css|build|lint|test|test-integration|e2e|ci}" >&2; exit 2 ;;
esac
