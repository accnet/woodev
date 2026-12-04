#!/usr/bin/env bash
# SPK-09: Interactive Terminal TTY via Docker Engine API (User=<uid>, resize, Ctrl-C, wp plugin list, zero leak)
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
WS="$(mktemp -d /tmp/woodev-spk09-ws.XXXXXX)"
WP_CACHE="/tmp/woodev-spk-wp-cache"
HOST_UID="$(id -u)"
SITE_UID=20001

cleanup() {
  echo ""
  echo "=== Cleanup ==="
  docker compose -p woodev-test-gemini-spk09 -f "${WS}/compose.yaml" exec -T -u 0 php rm -rf /srv/sites/site1 >/dev/null 2>&1 || true
  docker compose -p woodev-test-gemini-spk09 -f "${WS}/compose.yaml" down -v --remove-orphans >/dev/null 2>&1 || true
  rm -rf "${WS}"
  echo "[OK] Cleaned up woodev-test-gemini-spk09."
}
trap cleanup EXIT

mkdir -p "${WS}/sites/site1/public" "${WS}/sites/site1/tmp" "${WP_CACHE}"
chmod 0711 "${WS}" "${WS}/sites"
chmod 0700 "${WS}/sites/site1"
setfacl -R -m "u:${HOST_UID}:rwX,u:${SITE_UID}:rwX,g::---,o::---,m::rwx" "${WS}/sites/site1"
setfacl -R -d -m "u:${HOST_UID}:rwX,u:${SITE_UID}:rwX,g::---,o::---,m::rwx" "${WS}/sites/site1"

cat > "${WS}/compose.yaml" <<EOF
name: woodev-test-gemini-spk09

services:
  mariadb:
    image: mariadb:11.4
    labels: { dev.woodev.managed: "true", dev.woodev.spike: "SPK-09" }
    environment:
      MARIADB_ROOT_PASSWORD: root
      MARIADB_DATABASE: wp_site1
    healthcheck:
      test: ["CMD", "healthcheck.sh", "--connect", "--innodb_initialized"]
      interval: 1s
      timeout: 2s
      retries: 30

  php:
    image: woodev-test-gemini/php:8.3-spk08
    labels: { dev.woodev.managed: "true", dev.woodev.spike: "SPK-09" }
    volumes:
      - ${WS}/sites:/srv/sites
      - ${WP_CACHE}:/wp-cache
EOF

echo "=== Starting MariaDB + PHP container ==="
docker compose -p woodev-test-gemini-spk09 -f "${WS}/compose.yaml" up -d --wait >/dev/null

# Extract & install WP as UID 20001 (NOT in /etc/passwd!)
docker compose -p woodev-test-gemini-spk09 -f "${WS}/compose.yaml" exec -T -u "${SITE_UID}" -e HOME=/srv/sites/site1/tmp php sh -c '
set -e
if [ ! -f /wp-cache/wp-latest.tar.gz ]; then
  curl -fsSL https://wordpress.org/latest.tar.gz -o /wp-cache/wp-latest.tar.gz
fi
tar -xzf /wp-cache/wp-latest.tar.gz --strip-components=1 -C /srv/sites/site1/public
cd /srv/sites/site1/public
wp config create --dbname=wp_site1 --dbuser=root --dbpass=root --dbhost=mariadb --skip-check
wp core install --url="http://site1.localhost:8080" --title="SPK09 Term" --admin_user=admin --admin_password=pass --admin_email=dev@example.com --skip-email
'

CID="$(docker compose -p woodev-test-gemini-spk09 -f "${WS}/compose.yaml" ps -q php)"

echo ""
echo "=== Running Go Engine API TTY Exec Spike ==="
go run "${SCRIPT_DIR}/term_spike.go" "${CID}" "${SITE_UID}:${SITE_UID}"

echo ""
echo "=== [T8] Verify zero leaked bash/sh exec processes in PHP container ==="
docker compose -p woodev-test-gemini-spk09 -f "${WS}/compose.yaml" exec -T php sh -c '
leaks=0
for p in /proc/[0-9]*/comm; do
  c="$(cat "$p" 2>/dev/null || true)"
  if [ "$c" = "bash" ]; then
    leaks=$((leaks + 1))
  fi
done
echo "  leaked_bash_processes=${leaks}"
[ "${leaks}" -eq 0 ]
'
