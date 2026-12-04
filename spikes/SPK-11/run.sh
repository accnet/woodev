#!/usr/bin/env bash
# SPK-11: Resource benchmark — Shared LEMP (1/5/10 WP sites) vs 10 per-site isolated stacks (LocalWP/DDEV style)
set -euo pipefail

WS="$(mktemp -d /tmp/woodev-spk11-ws.XXXXXX)"
WP_CACHE="/tmp/woodev-spk-wp-cache"
HOST_UID="$(id -u)"
HTTP_PORT="$(python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1",0)); print(s.getsockname()[1]); s.close()')"

cleanup() {
  echo ""
  echo "=== Cleanup ==="
  docker compose -p woodev-test-gemini-spk11-shared -f "${WS}/shared-compose.yaml" exec -T -u 0 php rm -rf /srv/sites >/dev/null 2>&1 || true
  docker compose -p woodev-test-gemini-spk11-shared -f "${WS}/shared-compose.yaml" down -v --remove-orphans >/dev/null 2>&1 || true
  docker compose -p woodev-test-gemini-spk11-iso -f "${WS}/iso-compose.yaml" down -v --remove-orphans >/dev/null 2>&1 || true
  rm -rf "${WS}"
  echo "[OK] Cleaned up woodev-test-gemini-spk11-*."
}
trap cleanup EXIT

mkdir -p "${WS}/sites" "${WS}/fpm/pools" "${WS}/nginx" "${WP_CACHE}"
chmod 0711 "${WS}" "${WS}/sites"

# Ensure WP cache exists
if [[ ! -f "${WP_CACHE}/wp-latest.tar.gz" ]]; then
  curl -fsSL https://wordpress.org/latest.tar.gz -o "${WP_CACHE}/wp-latest.tar.gz"
fi

cat > "${WS}/fpm/php-fpm.conf" <<'EOF'
[global]
pid = /run/woodev-fpm/php-fpm.pid
error_log = /proc/self/fd/2
daemonize = no
include = /etc/woodev-fpm/pools/*.conf
EOF

# Seed 1 default placeholder pool so FPM starts cleanly
cat > "${WS}/fpm/pools/site1.conf" <<'EOF'
[site1]
user = 20001
group = 20001
listen = /run/woodev-fpm/site1.sock
listen.owner = 101
listen.group = 101
listen.mode = 0660
pm = ondemand
pm.max_children = 4
pm.process_idle_timeout = 5s
EOF

cat > "${WS}/shared-compose.yaml" <<EOF
name: woodev-test-gemini-spk11-shared

services:
  nginx:
    image: nginx:1.27-alpine
    labels: { dev.woodev.managed: "true", dev.woodev.spike: "SPK-11" }
    volumes:
      - ${WS}/sites:/srv/sites:ro
      - ${WS}/nginx:/etc/nginx/conf.d:ro
      - fpm_sockets:/run/woodev-fpm
    ports:
      - "127.0.0.1:${HTTP_PORT}:8080"

  php:
    image: woodev-test-gemini/php:8.3-spk08
    labels: { dev.woodev.managed: "true", dev.woodev.spike: "SPK-11" }
    volumes:
      - ${WS}/sites:/srv/sites
      - ${WS}/fpm:/etc/woodev-fpm:ro
      - ${WP_CACHE}:/wp-cache:ro
      - fpm_sockets:/run/woodev-fpm
    entrypoint: ["/bin/sh", "-c"]
    command: ["mkdir -p /run/woodev-fpm && chmod 0755 /run/woodev-fpm && exec php-fpm -F -y /etc/woodev-fpm/php-fpm.conf"]

  mariadb:
    image: mariadb:11.4
    labels: { dev.woodev.managed: "true", dev.woodev.spike: "SPK-11" }
    environment:
      MARIADB_ROOT_PASSWORD: root
    healthcheck:
      test: ["CMD", "healthcheck.sh", "--connect", "--innodb_initialized"]
      interval: 1s
      timeout: 2s
      retries: 30

  valkey:
    image: valkey/valkey:8-alpine
    labels: { dev.woodev.managed: "true", dev.woodev.spike: "SPK-11" }

  mailpit:
    image: axllent/mailpit:latest
    labels: { dev.woodev.managed: "true", dev.woodev.spike: "SPK-11" }

volumes:
  fpm_sockets:
    labels: { dev.woodev.managed: "true", dev.woodev.spike: "SPK-11" }
EOF

measure_project() {
  local proj="$1"
  local label="$2"
  local cids
  cids="$(docker ps -q --filter "label=com.docker.compose.project=${proj}")"
  python3 - "${label}" ${cids} <<'PY'
import subprocess, sys, re

label = sys.argv[1]
cids = sys.argv[2:]
out = subprocess.check_output(
    ["docker", "stats", "--no-stream", "--format", "{{.Name}}\t{{.MemUsage}}\t{{.CPUPerc}}"] + cids,
    text=True
)

def parse_mib(s):
    m = re.match(r"([0-9.]+)\s*(KiB|MiB|GiB|B)", s.strip())
    if not m:
        return 0.0
    v, u = float(m.group(1)), m.group(2)
    return {"B": v/(1024*1024), "KiB": v/1024, "MiB": v, "GiB": v*1024}[u]

total_mem = 0.0
total_cpu = 0.0
rows = []
for line in out.strip().splitlines():
    name, mem, cpu = line.split("\t")
    used = parse_mib(mem.split("/")[0])
    cpuv = float(cpu.rstrip("%") or "0")
    total_mem += used
    total_cpu += cpuv
    rows.append((name, used, cpuv))

print(f"  [{label}] containers={len(rows)}  TOTAL_RAM={total_mem:.1f} MiB  TOTAL_CPU={total_cpu:.2f}%")
if len(rows) <= 6:
    for n, m, c in sorted(rows):
        print(f"    - {n}: {m:.1f} MiB, CPU {c:.2f}%")
PY
}

provision_site() {
  local idx="$1"
  local uid=$((20000 + idx))
  mkdir -p "${WS}/sites/site${idx}/public" "${WS}/sites/site${idx}/tmp"
  chmod 0700 "${WS}/sites/site${idx}"
  setfacl -R -m "u:${HOST_UID}:rwX,u:${uid}:rwX,u:101:rX,g::---,o::---,m::rwx" "${WS}/sites/site${idx}"
  setfacl -R -d -m "u:${HOST_UID}:rwX,u:${uid}:rwX,u:101:rX,g::---,o::---,m::rwx" "${WS}/sites/site${idx}"

  cat > "${WS}/fpm/pools/site${idx}.conf" <<EOF
[site${idx}]
user = ${uid}
group = ${uid}
listen = /run/woodev-fpm/site${idx}.sock
listen.owner = 101
listen.group = 101
listen.mode = 0660
pm = ondemand
pm.max_children = 4
pm.process_idle_timeout = 5s
EOF

  cat > "${WS}/nginx/site${idx}.conf" <<EOF
server {
    listen 8080;
    server_name site${idx}.localhost;
    root /srv/sites/site${idx}/public;
    index index.php;
    location / { try_files \$uri \$uri/ /index.php?\$args; }
    location ~ \.php\$ {
        include fastcgi_params;
        fastcgi_param SCRIPT_FILENAME \$document_root\$fastcgi_script_name;
        fastcgi_pass unix:/run/woodev-fpm/site${idx}.sock;
    }
}
EOF

  docker compose -p woodev-test-gemini-spk11-shared -f "${WS}/shared-compose.yaml" exec -T mariadb \
    mariadb -uroot -proot -e "CREATE DATABASE IF NOT EXISTS wp_site${idx} CHARACTER SET utf8mb4;"
  docker compose -p woodev-test-gemini-spk11-shared -f "${WS}/shared-compose.yaml" exec -T -u "${uid}:${uid}" -e HOME="/srv/sites/site${idx}/tmp" php sh -c "
    tar -xzf /wp-cache/wp-latest.tar.gz --strip-components=1 -C /srv/sites/site${idx}/public
    cd /srv/sites/site${idx}/public
    wp config create --dbname=wp_site${idx} --dbuser=root --dbpass=root --dbhost=mariadb --skip-check >/dev/null
    wp core install --url='http://site${idx}.localhost:${HTTP_PORT}' --title='Site ${idx}' --admin_user=admin --admin_password=pass --admin_email=dev@example.com --skip-email >/dev/null
  "
}

reload_and_hit() {
  local count="$1"
  docker compose -p woodev-test-gemini-spk11-shared -f "${WS}/shared-compose.yaml" kill -s USR2 php >/dev/null
  docker compose -p woodev-test-gemini-spk11-shared -f "${WS}/shared-compose.yaml" exec -T nginx nginx -s reload >/dev/null
  sleep 0.5
  for i in $(seq 1 "${count}"); do
    code="$(curl -s -o /dev/null -w '%{http_code}' -H "Host: site${i}.localhost:${HTTP_PORT}" "http://127.0.0.1:${HTTP_PORT}/")"
    if [[ "${code}" != "200" ]]; then
      echo "  [ERROR] site${i} returned HTTP ${code}"
      exit 1
    fi
  done
}

echo "=== [Part 1] Shared LEMP Stack (nginx + php-8.3 + mariadb + valkey + mailpit = 5 containers) ==="
docker compose -p woodev-test-gemini-spk11-shared -f "${WS}/shared-compose.yaml" up -d --wait >/dev/null

provision_site 1
reload_and_hit 1
sleep 8
measure_project woodev-test-gemini-spk11-shared "Shared LEMP — 1 WP site (idle after request)"

for i in 2 3 4 5; do provision_site "${i}"; done
reload_and_hit 5
sleep 8
measure_project woodev-test-gemini-spk11-shared "Shared LEMP — 5 WP sites (idle after requests)"

for i in 6 7 8 9 10; do provision_site "${i}"; done
reload_and_hit 10
sleep 8
measure_project woodev-test-gemini-spk11-shared "Shared LEMP — 10 WP sites (idle after requests)"

# Stop shared stack before baseline so memory is cleanly isolated
docker compose -p woodev-test-gemini-spk11-shared -f "${WS}/shared-compose.yaml" exec -T -u 0 php rm -rf /srv/sites >/dev/null 2>&1 || true
docker compose -p woodev-test-gemini-spk11-shared -f "${WS}/shared-compose.yaml" down -v --remove-orphans >/dev/null

echo ""
echo "=== [Part 2] Baseline: 10 isolated per-site LEMP stacks (10x nginx + 10x php + 10x mariadb = 30 containers) ==="
{
  echo "name: woodev-test-gemini-spk11-iso"
  echo "services:"
  for i in $(seq 1 10); do
    cat <<EOF
  nginx_${i}:
    image: nginx:1.27-alpine
    labels: { dev.woodev.managed: "true", dev.woodev.spike: "SPK-11" }
  php_${i}:
    image: woodev-test-gemini/php:8.3-spk08
    labels: { dev.woodev.managed: "true", dev.woodev.spike: "SPK-11" }
  mariadb_${i}:
    image: mariadb:11.4
    labels: { dev.woodev.managed: "true", dev.woodev.spike: "SPK-11" }
    environment:
      MARIADB_ROOT_PASSWORD: root
EOF
  done
} > "${WS}/iso-compose.yaml"

docker compose -p woodev-test-gemini-spk11-iso -f "${WS}/iso-compose.yaml" up -d >/dev/null
echo "  Waiting 15s for 10x MariaDB instances to initialize & settle..."
sleep 15
measure_project woodev-test-gemini-spk11-iso "Isolated Baseline — 10 sites (30 containers, idle)"
