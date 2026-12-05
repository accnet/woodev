#!/usr/bin/env bash
set -euo pipefail

# User-space WooDev installer (zero sudo required; installs to ~/.local/bin/woodev).
VERSION="${WOODEV_VERSION:-v0.1.0}"
INSTALL_DIR="${WOODEV_INSTALL_DIR:-${HOME}/.local/bin}"
DIST_DIR="${WOODEV_DIST_DIR:-}"
RELEASE_BASE_URL="${WOODEV_RELEASE_URL:-https://github.com/accnet/woodev/releases/download/${VERSION}}"

OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
if [ "$OS" != "linux" ]; then
  echo "error: WooDev runs on Linux / WSL2 (detected OS: $OS)" >&2
  exit 1
fi

RAW_ARCH="$(uname -m)"
case "$RAW_ARCH" in
  x86_64|amd64) ARCH="amd64" ;;
  aarch64|arm64) ARCH="arm64" ;;
  *)
    echo "error: unsupported CPU architecture: $RAW_ARCH (supported: amd64, arm64)" >&2
    exit 1
    ;;
esac

ARTIFACT="woodev-${VERSION}-linux-${ARCH}"
TMP_DIR="$(mktemp -d)"
trap 'rm -rf "$TMP_DIR"' EXIT

if [ -n "$DIST_DIR" ]; then
  if [ ! -f "${DIST_DIR}/${ARTIFACT}" ] || [ ! -f "${DIST_DIR}/SHA256SUMS" ]; then
    echo "error: expected ${ARTIFACT} and SHA256SUMS inside ${DIST_DIR}" >&2
    exit 1
  fi
  cp "${DIST_DIR}/${ARTIFACT}" "${TMP_DIR}/${ARTIFACT}"
  cp "${DIST_DIR}/SHA256SUMS" "${TMP_DIR}/SHA256SUMS"
else
  if ! command -v curl >/dev/null 2>&1; then
    echo "error: curl is required to download WooDev releases" >&2
    exit 1
  fi
  echo "==> Downloading ${ARTIFACT} and SHA256SUMS..."
  curl -fsSL "${RELEASE_BASE_URL}/${ARTIFACT}" -o "${TMP_DIR}/${ARTIFACT}"
  curl -fsSL "${RELEASE_BASE_URL}/SHA256SUMS" -o "${TMP_DIR}/SHA256SUMS"
fi

echo "==> Verifying SHA256 checksum..."
(
  cd "$TMP_DIR"
  grep " ${ARTIFACT}\$" SHA256SUMS | sha256sum -c -
)

mkdir -p "$INSTALL_DIR"
install -m 0755 "${TMP_DIR}/${ARTIFACT}" "${INSTALL_DIR}/woodev"

echo "==> Installed WooDev to ${INSTALL_DIR}/woodev"
"${INSTALL_DIR}/woodev" version

case ":${PATH}:" in
  *":${INSTALL_DIR}:"*) ;;
  *)
    echo ""
    echo "NOTE: ${INSTALL_DIR} is not currently in your PATH."
    echo "Add this line to ~/.bashrc or ~/.zshrc:"
    echo "  export PATH=\"${INSTALL_DIR}:\$PATH\""
    ;;
esac

echo ""
echo "Next steps:"
echo "  woodev doctor   # verify Docker, Compose, ACL, and free ports"
echo "  woodev init     # initialize workspace & start shared LEMP stack"
echo "  woodev open     # open the authenticated WooDev web panel"
