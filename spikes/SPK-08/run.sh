#!/usr/bin/env bash
# SPK-08: Local PHP 8.3 image build via Docker Engine API stream (ADR-015)
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
TAG="woodev-test-gemini/php:8.3-spk08"

echo "=== [T1] Cold build via Docker Engine API /build stream ==="
go run "${SCRIPT_DIR}/build_stream.go" "${SCRIPT_DIR}/Dockerfile" "${TAG}"

echo ""
echo "=== [T2] Warm build (layer cache hit) via Docker Engine API /build stream ==="
go run "${SCRIPT_DIR}/build_stream.go" "${SCRIPT_DIR}/Dockerfile" "${TAG}"

echo ""
echo "=== [T3] Image size & verification (php -m, wp, composer, msmtp, acl, glibc iconv) ==="
docker images "${TAG}" --format "Image: {{.Repository}}:{{.Tag}}  Size: {{.Size}}"

docker run --rm --label dev.woodev.managed=true "${TAG}" sh -c '
echo "PHP version: $(php -v | head -n 1)"
echo "Loaded extensions:"
php -m | tr "\n" " "; echo ""
echo "Verify required extensions:"
for ext in bcmath exif gd imagick intl mysqli "Zend OPcache" pdo_mysql redis soap zip; do
  if php -m | grep -qx "$ext"; then
    printf "  %-14s PASS\n" "$ext"
  else
    printf "  %-14s FAIL\n" "$ext"
    exit 1
  fi
done
echo "Verify xdebug NOT loaded by default: $(php -m | grep -qx xdebug && echo LOADED_FAIL || echo DISABLED_PASS)"
echo "Verify xdebug.so exists for -debug profile: $(ls /usr/local/lib/php/extensions/*/xdebug.so)"
echo "WP-CLI: $(wp --allow-root --version)"
echo "Composer: $(composer --version 2>/dev/null | head -n 1)"
echo "msmtp: $(msmtp --version | head -n 1)"
echo "setfacl: $(setfacl --version)"
echo "glibc iconv TRANSLIT check: $(php -r "echo iconv(\"UTF-8\", \"ASCII//TRANSLIT\", \"Cà phê Việt Nam\");")"
'
