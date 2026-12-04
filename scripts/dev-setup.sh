#!/usr/bin/env bash
# WooDev local development toolchain installer (no sudo required).
# Installs pinned versions with SHA256 verification into ~/.local/{go,bin,share/woodev-playwright}.
set -euo pipefail

GO_VERSION="1.27.4"
GO_SHA256_AMD64="7226736c2339719cda28fbf3a54d71aa63bcefe376e98cef00034268dab24840"

TEMPL_VERSION="v0.3.1118"
TEMPL_SHA256_AMD64="9dbe3b1d44c96eb4261c39c30b03efc2388c5c328b3fb3759ec3eebf96e5bc8a"

TAILWIND_VERSION="v4.3.5"
TAILWIND_SHA256_AMD64="e47695cee3f0d90623a91f3939b08bdee610eb5ad99340adff9d4145b284d6cc"

GOLANGCI_VERSION="v2.15.0"
GOLANGCI_SHA256_AMD64="9b7fe6a6bf6334b98decf8d86b11415ea7889afdabdd1959fdce23af2a9ebcea"

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/.." && pwd)"
LOCAL_DIR="${HOME}/.local"
BIN_DIR="${LOCAL_DIR}/bin"
GO_ROOT="${LOCAL_DIR}/go"
E2E_DIR="${REPO_ROOT}/e2e"

ARCH="$(uname -m)"
if [[ "${ARCH}" != "x86_64" ]]; then
  echo "[ERROR] Unsupported architecture: ${ARCH}. This script currently pins linux/amd64 checksums." >&2
  exit 1
fi

for cmd in curl sha256sum tar node npm; do
  if ! command -v "${cmd}" >/dev/null 2>&1; then
    echo "[ERROR] Required command '${cmd}' not found in PATH." >&2
    exit 1
  fi
done

mkdir -p "${BIN_DIR}"
TMP_DIR="$(mktemp -d "${TMPDIR:-/tmp}/woodev-dev-setup.XXXXXX")"
trap 'rm -rf "${TMP_DIR}"' EXIT

download_and_verify() {
  local label="$1"
  local url="$2"
  local expected_sha="$3"
  local dest="$4"

  echo "[INFO] Downloading ${label} from ${url}..."
  if ! curl -fSL --retry 2 --connect-timeout 15 -o "${dest}" "${url}"; then
    echo "[ERROR] Failed to download ${label} (check network connectivity). No partial binary was installed." >&2
    exit 1
  fi

  local actual_sha
  actual_sha="$(sha256sum "${dest}" | awk '{print $1}')"
  if [[ "${actual_sha}" != "${expected_sha}" ]]; then
    echo "[ERROR] Checksum mismatch for ${label}!" >&2
    echo "  expected: ${expected_sha}" >&2
    echo "  actual:   ${actual_sha}" >&2
    exit 1
  fi
  echo "[OK] Verified SHA256 for ${label}."
}

install_go() {
  local current=""
  if [[ -x "${GO_ROOT}/bin/go" ]]; then
    current="$("${GO_ROOT}/bin/go" version | awk '{print $3}')"
  fi

  if [[ "${current}" == "go${GO_VERSION}" ]]; then
    echo "[SKIP] Go ${GO_VERSION} already installed at ${GO_ROOT}."
  else
    local archive="${TMP_DIR}/go${GO_VERSION}.linux-amd64.tar.gz"
    download_and_verify "Go ${GO_VERSION}" \
      "https://go.dev/dl/go${GO_VERSION}.linux-amd64.tar.gz" \
      "${GO_SHA256_AMD64}" \
      "${archive}"

    local stage="${LOCAL_DIR}/go.stage.$$"
    rm -rf "${stage}"
    mkdir -p "${stage}"
    tar -C "${stage}" -xzf "${archive}"

    local backup="${LOCAL_DIR}/go.old.$$"
    rm -rf "${backup}"
    if [[ -d "${GO_ROOT}" ]]; then
      mv "${GO_ROOT}" "${backup}"
    fi
    mv "${stage}/go" "${GO_ROOT}"
    rm -rf "${stage}" "${backup}"
    echo "[OK] Installed Go ${GO_VERSION} into ${GO_ROOT}."
  fi

  ln -sfn "${GO_ROOT}/bin/go" "${BIN_DIR}/go"
  ln -sfn "${GO_ROOT}/bin/gofmt" "${BIN_DIR}/gofmt"
}

install_templ() {
  local current=""
  if [[ -x "${BIN_DIR}/templ" ]]; then
    current="$("${BIN_DIR}/templ" version 2>/dev/null | head -n 1 || true)"
  fi

  if [[ "${current}" == *"${TEMPL_VERSION}"* ]]; then
    echo "[SKIP] templ ${TEMPL_VERSION} already installed."
    return
  fi

  local archive="${TMP_DIR}/templ.tar.gz"
  download_and_verify "templ ${TEMPL_VERSION}" \
    "https://github.com/a-h/templ/releases/download/${TEMPL_VERSION}/templ_Linux_x86_64.tar.gz" \
    "${TEMPL_SHA256_AMD64}" \
    "${archive}"

  mkdir -p "${TMP_DIR}/templ"
  tar -C "${TMP_DIR}/templ" -xzf "${archive}"
  install -m 0755 "${TMP_DIR}/templ/templ" "${BIN_DIR}/templ.tmp"
  mv -f "${BIN_DIR}/templ.tmp" "${BIN_DIR}/templ"
  echo "[OK] Installed templ ${TEMPL_VERSION} into ${BIN_DIR}/templ."
}

install_tailwindcss() {
  local ver_plain="${TAILWIND_VERSION#v}"
  local current=""
  if [[ -x "${BIN_DIR}/tailwindcss" ]]; then
    current="$("${BIN_DIR}/tailwindcss" --help 2>/dev/null | head -n 1 || true)"
  fi

  if [[ "${current}" == *"${ver_plain}"* ]]; then
    echo "[SKIP] tailwindcss ${TAILWIND_VERSION} already installed."
    return
  fi

  local bin="${TMP_DIR}/tailwindcss-linux-x64"
  download_and_verify "tailwindcss ${TAILWIND_VERSION}" \
    "https://github.com/tailwindlabs/tailwindcss/releases/download/${TAILWIND_VERSION}/tailwindcss-linux-x64" \
    "${TAILWIND_SHA256_AMD64}" \
    "${bin}"

  install -m 0755 "${bin}" "${BIN_DIR}/tailwindcss.tmp"
  mv -f "${BIN_DIR}/tailwindcss.tmp" "${BIN_DIR}/tailwindcss"
  echo "[OK] Installed tailwindcss ${TAILWIND_VERSION} into ${BIN_DIR}/tailwindcss."
}

install_golangci_lint() {
  local ver_plain="${GOLANGCI_VERSION#v}"
  local current=""
  if [[ -x "${BIN_DIR}/golangci-lint" ]]; then
    current="$("${BIN_DIR}/golangci-lint" --version 2>/dev/null | head -n 1 || true)"
  fi

  if [[ "${current}" == *"${ver_plain}"* ]]; then
    echo "[SKIP] golangci-lint ${GOLANGCI_VERSION} already installed."
    return
  fi

  local archive="${TMP_DIR}/golangci-lint.tar.gz"
  download_and_verify "golangci-lint ${GOLANGCI_VERSION}" \
    "https://github.com/golangci/golangci-lint/releases/download/${GOLANGCI_VERSION}/golangci-lint-${ver_plain}-linux-amd64.tar.gz" \
    "${GOLANGCI_SHA256_AMD64}" \
    "${archive}"

  mkdir -p "${TMP_DIR}/golangci"
  tar -C "${TMP_DIR}/golangci" -xzf "${archive}"
  install -m 0755 "${TMP_DIR}/golangci/golangci-lint-${ver_plain}-linux-amd64/golangci-lint" "${BIN_DIR}/golangci-lint.tmp"
  mv -f "${BIN_DIR}/golangci-lint.tmp" "${BIN_DIR}/golangci-lint"
  echo "[OK] Installed golangci-lint ${GOLANGCI_VERSION} into ${BIN_DIR}/golangci-lint."
}

install_playwright() {
  if [[ -x "${E2E_DIR}/node_modules/.bin/playwright" ]]; then
    echo "[SKIP] Playwright already installed in ${E2E_DIR}/node_modules."
  else
    echo "[INFO] Installing Playwright into ${E2E_DIR}..."
    mkdir -p "${E2E_DIR}"
    if [[ ! -f "${E2E_DIR}/package.json" ]]; then
      printf '{"name":"woodev-e2e","private":true,"devDependencies":{"@playwright/test":"^1.59.0"}}\n' > "${E2E_DIR}/package.json"
    fi
    if ! npm install --prefix "${E2E_DIR}" --no-audit --no-fund; then
      echo "[ERROR] Failed to install @playwright/test (check network connectivity)." >&2
      exit 1
    fi
    echo "[OK] Installed @playwright/test into ${E2E_DIR}."
  fi
  ln -sfn "${E2E_DIR}/node_modules/.bin/playwright" "${BIN_DIR}/playwright"
}

install_go
install_templ
install_tailwindcss
install_golangci_lint
install_playwright

export PATH="${BIN_DIR}:${GO_ROOT}/bin:${PATH}"

echo ""
echo "=== Verification ==="
go version
templ version
tailwindcss --help | head -n 2
golangci-lint --version | head -n 1
(cd "${E2E_DIR}" && npx --no-install playwright --version)
echo "[DONE] WooDev dev toolchain ready."
