#!/usr/bin/env bash
# SPK-07: Compose v5.6 selective recreate, --wait healthchecks, bind mount downtime, labels (ADR-003, ADR-008)
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
WS="$(mktemp -d /tmp/woodev-spk07-ws.XXXXXX)"
EXT_REPO="$(mktemp -d /tmp/woodev-spk07-ext.XXXXXX)"
HTTP_PORT="$(python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1",0)); print(s.getsockname()[1]); s.close()')"

echo "plugin-v1" > "${EXT_REPO}/readme.txt"
mkdir -p "${WS}/sites" "${WS}/nginx"

cat > "${WS}/nginx/default.conf" <<'EOF'
server {
    listen 8080;
    location /health { return 200 "ok\n"; }
}
EOF

cleanup() {
  echo ""
  echo "=== Cleanup ==="
  docker compose -p woodev-test-gemini-spk07 -f "${WS}/compose.yaml" down -v --remove-orphans >/dev/null 2>&1 || true
  rm -rf "${WS}" "${EXT_REPO}"
  echo "[OK] Cleaned up woodev-test-gemini-spk07."
}
trap cleanup EXIT

render_compose() {
  local php_ext_mount="$1"
  local nginx_ext_mount="$2"
  cat > "${WS}/compose.yaml" <<EOF
name: woodev-test-gemini-spk07

services:
  nginx:
    image: nginx:1.27-alpine
    labels:
      dev.woodev.managed: "true"
      dev.woodev.component: "nginx"
    volumes:
      - ${WS}/sites:/srv/sites:ro
      - ${WS}/nginx:/etc/nginx/conf.d:ro
${nginx_ext_mount}
    ports:
      - "127.0.0.1:${HTTP_PORT}:8080"
    healthcheck:
      test: ["CMD-SHELL", "wget -q -O /dev/null http://127.0.0.1:8080/health || exit 1"]
      interval: 1s
      timeout: 2s
      retries: 15
      start_period: 1s

  php83:
    image: php:8.3-fpm
    labels:
      dev.woodev.managed: "true"
      dev.woodev.component: "php"
      dev.woodev.runtime: "php83"
    volumes:
      - ${WS}/sites:/srv/sites
${php_ext_mount}
    healthcheck:
      test: ["CMD-SHELL", "php-fpm -t >/dev/null 2>&1"]
      interval: 1s
      timeout: 2s
      retries: 15
      start_period: 1s

  php83_b:
    image: php:8.3-fpm
    labels:
      dev.woodev.managed: "true"
      dev.woodev.component: "php"
      dev.woodev.runtime: "php83_b"
    volumes:
      - ${WS}/sites:/srv/sites
    healthcheck:
      test: ["CMD-SHELL", "php-fpm -t >/dev/null 2>&1"]
      interval: 1s
      timeout: 2s
      retries: 15
      start_period: 1s

  mariadb:
    image: mariadb:11.4
    labels:
      dev.woodev.managed: "true"
      dev.woodev.component: "mariadb"
    environment:
      MARIADB_ROOT_PASSWORD: spk07_test_password
      MARIADB_DATABASE: spk07_db
    volumes:
      - mariadb_data:/var/lib/mysql
    healthcheck:
      test: ["CMD", "healthcheck.sh", "--connect", "--innodb_initialized"]
      interval: 2s
      timeout: 3s
      retries: 30
      start_period: 5s

volumes:
  mariadb_data:
    labels:
      dev.woodev.managed: "true"
      dev.woodev.component: "mariadb"
EOF
}

get_ids() {
  for svc in nginx php83 php83_b mariadb; do
    cid="$(docker compose -p woodev-test-gemini-spk07 -f "${WS}/compose.yaml" ps -q "${svc}")"
    printf "%s=%s " "${svc}" "${cid:0:12}"
  done
  echo ""
}

echo "=== [Step 1] Initial compose config validate + up -d --wait ==="
render_compose "" ""
docker compose -p woodev-test-gemini-spk07 -f "${WS}/compose.yaml" config --quiet
t0=$(date +%s%3N)
docker compose -p woodev-test-gemini-spk07 -f "${WS}/compose.yaml" up -d --wait
t1=$(date +%s%3N)
echo "Initial up -d --wait duration: $((t1 - t0)) ms"
IDS_INITIAL="$(get_ids)"
echo "IDs initial: ${IDS_INITIAL}"

# Seed DB row to verify volume persistence
docker compose -p woodev-test-gemini-spk07 -f "${WS}/compose.yaml" exec -T mariadb \
  mariadb -uroot -pspk07_test_password spk07_db -e "CREATE TABLE persist_test (id INT PRIMARY KEY, v VARCHAR(32)); INSERT INTO persist_test VALUES (1, 'alive');"

echo ""
echo "=== [Step 2] Add bind mount ONLY to php83 -> up -d --wait ==="
render_compose "      - ${EXT_REPO}:/srv/ext/my-plugin:ro" ""
t0=$(date +%s%3N)
docker compose -p woodev-test-gemini-spk07 -f "${WS}/compose.yaml" up -d --wait
t1=$(date +%s%3N)
echo "Selective php83 recreate duration: $((t1 - t0)) ms"
IDS_AFTER_PHP="$(get_ids)"
echo "IDs after php83 mount: ${IDS_AFTER_PHP}"
echo "Verify mount readable in php83: $(docker compose -p woodev-test-gemini-spk07 -f "${WS}/compose.yaml" exec -T php83 cat /srv/ext/my-plugin/readme.txt)"

echo ""
echo "=== [Step 3] Add bind mount to nginx too -> measure HTTP downtime ==="
render_compose "      - ${EXT_REPO}:/srv/ext/my-plugin:ro" "      - ${EXT_REPO}:/srv/ext/my-plugin:ro"
# Background HTTP probe every 50ms
python3 - "${HTTP_PORT}" > "${WS}/probe.log" <<'PY' &
import sys, time, urllib.request
port = int(sys.argv[1])
url = f"http://127.0.0.1:{port}/health"
down_start = None
down_end = None
fails = 0
oks = 0
t_end = time.time() + 10
while time.time() < t_end:
    now = time.time()
    try:
        with urllib.request.urlopen(url, timeout=0.5) as r:
            if r.status == 200:
                oks += 1
                if down_start is not None and down_end is None:
                    down_end = now
    except Exception:
        fails += 1
        if down_start is None:
            down_start = now
    time.sleep(0.05)
dur_ms = int((down_end - down_start) * 1000) if (down_start and down_end) else 0
print(f"probe_oks={oks} probe_fails={fails} downtime_ms={dur_ms}")
PY
PROBE_PID=$!
sleep 0.3
t0=$(date +%s%3N)
docker compose -p woodev-test-gemini-spk07 -f "${WS}/compose.yaml" up -d --wait
t1=$(date +%s%3N)
echo "Nginx recreate duration: $((t1 - t0)) ms"
wait "${PROBE_PID}" || true
cat "${WS}/probe.log"
IDS_AFTER_NGINX="$(get_ids)"
echo "IDs after nginx mount: ${IDS_AFTER_NGINX}"

echo ""
echo "=== [Step 4] Verify MariaDB persistence & label isolation ==="
echo "MariaDB row after recreates: $(docker compose -p woodev-test-gemini-spk07 -f "${WS}/compose.yaml" exec -T mariadb mariadb -N -uroot -pspk07_test_password spk07_db -e 'SELECT v FROM persist_test WHERE id=1;')"
echo "Managed containers in this test project:"
docker ps --filter "label=dev.woodev.managed=true" --filter "label=com.docker.compose.project=woodev-test-gemini-spk07" --format "  {{.Names}} ({{.Status}})"
echo "Total non-woodev containers untouched: $(docker ps -a --format '{{.Names}}' | grep -E '^(saas-|fulfillment-core-)' | wc -l)"
