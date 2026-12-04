#!/usr/bin/env bash
# SPK-02: Multi-pool PHP-FPM in one container (ADR-005)
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
HOST_UID="$(id -u)"
WS="$(mktemp -d /tmp/woodev-spk02-ws.XXXXXX)"

NGINX_PORT="$(python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1",0)); print(s.getsockname()[1]); s.close()')"
export SPIKE_WS="${WS}"
export NGINX_PORT

cleanup() {
  echo ""
  echo "=== Cleanup ==="
  docker compose -f "${SCRIPT_DIR}/compose.yaml" down -v --remove-orphans >/dev/null 2>&1 || true
  rm -rf "${WS}"
  echo "[OK] Cleaned up woodev-test-gemini-spk02 and temp dirs."
}
trap cleanup EXIT

mkdir -p "${WS}/sites/site1/public" "${WS}/sites/site2/public" \
  "${WS}/fpm/live" "${WS}/fpm/staging" "${WS}/fpm/backup" \
  "${WS}/nginx"

chmod 0711 "${WS}" "${WS}/sites"
for pair in "site1:20001" "site2:20002"; do
  name="${pair%%:*}"; suid="${pair##*:}"
  chmod 0700 "${WS}/sites/${name}"
  setfacl -R -m "u:${HOST_UID}:rwX,u:${suid}:rwX,g::---,o::---,m::rwx" "${WS}/sites/${name}"
  setfacl -R -d -m "u:${HOST_UID}:rwX,u:${suid}:rwX,g::---,o::---,m::rwx" "${WS}/sites/${name}"
  # Nginx worker (UID 101 in alpine) also needs read+traverse for static files; in WooDev nginx reads static files via ACL u:101:rX!
  setfacl -R -m "u:101:rX" "${WS}/sites/${name}"
  setfacl -R -d -m "u:101:rX" "${WS}/sites/${name}"
done

# Master FPM configs: live and staging
cat > "${WS}/fpm/live-fpm.conf" <<'EOF'
[global]
pid = /run/woodev-fpm/php-fpm.pid
error_log = /proc/self/fd/2
daemonize = no
process_control_timeout = 10s
include = /etc/woodev-fpm/live/*.conf
EOF

cat > "${WS}/fpm/staging-fpm.conf" <<'EOF'
[global]
pid = /run/woodev-fpm/php-fpm.pid
error_log = /proc/self/fd/2
daemonize = no
process_control_timeout = 10s
include = /etc/woodev-fpm/staging/*.conf
EOF

# Pool 1: Unix socket (owned by nginx UID 101:101, mode 0660), named user site1
cat > "${WS}/fpm/live/site1.conf" <<'EOF'
[site1]
user = site1
group = site1
listen = /run/woodev-fpm/site1.sock
listen.owner = 101
listen.group = 101
listen.mode = 0660
pm = ondemand
pm.max_children = 4
pm.process_idle_timeout = 10s
ping.path = /__woodev_ping
ping.response = pong
php_admin_value[open_basedir] = /srv/sites/site1:/tmp
EOF

# Pool 2: TCP (for comparison) + numeric UID test (user = 20002, group = 20002)
cat > "${WS}/fpm/live/site2.conf" <<'EOF'
[site2]
user = 20002
group = 20002
listen = 0.0.0.0:9002
pm = ondemand
pm.max_children = 4
pm.process_idle_timeout = 10s
ping.path = /__woodev_ping
ping.response = pong
php_admin_value[open_basedir] = /srv/sites/site2:/tmp
EOF

# Nginx config routing site1 via unix socket and site2 via TCP
cat > "${WS}/nginx/default.conf" <<'EOF'
server {
    listen 8080;
    server_name site1.local;
    root /srv/sites/site1/public;
    location = /__woodev_ping {
        include fastcgi_params;
        fastcgi_param SCRIPT_FILENAME $document_root$fastcgi_script_name;
        fastcgi_pass unix:/run/woodev-fpm/site1.sock;
    }
    location ~ \.php$ {
        include fastcgi_params;
        fastcgi_param SCRIPT_FILENAME $document_root$fastcgi_script_name;
        fastcgi_pass unix:/run/woodev-fpm/site1.sock;
    }
}

server {
    listen 8080;
    server_name site2.local;
    root /srv/sites/site2/public;
    location = /__woodev_ping {
        include fastcgi_params;
        fastcgi_param SCRIPT_FILENAME $document_root$fastcgi_script_name;
        fastcgi_pass php:9002;
    }
    location ~ \.php$ {
        include fastcgi_params;
        fastcgi_param SCRIPT_FILENAME $document_root$fastcgi_script_name;
        fastcgi_pass php:9002;
    }
}
EOF

# PHP test scripts
cat > "${WS}/sites/site1/public/info.php" <<'PHP'
<?php
$st = opcache_get_status(false);
echo json_encode([
    'uid' => posix_geteuid(),
    'gid' => posix_getegid(),
    'opcache_enabled' => $st['opcache_enabled'] ?? false,
    'validate_permission' => ini_get('opcache.validate_permission'),
    'open_basedir' => ini_get('open_basedir'),
]);
PHP

cat > "${WS}/sites/site1/public/slow.php" <<'PHP'
<?php
sleep(2);
echo "SLOW_COMPLETED_OK";
PHP

cat > "${WS}/sites/site1/public/escape.php" <<'PHP'
<?php
$r = @file_get_contents('/srv/sites/site2/public/secret.php');
echo $r === false ? "BLOCKED" : "LEAKED";
PHP

cat > "${WS}/sites/site2/public/info.php" <<'PHP'
<?php
echo json_encode([
    'uid' => posix_geteuid(),
    'gid' => posix_getegid(),
    'open_basedir' => ini_get('open_basedir'),
]);
PHP

cat > "${WS}/sites/site2/public/secret.php" <<'PHP'
<?php echo "SECRET_FROM_SITE2";
PHP

# Shared-path OPcache validate_permission test: file in /tmp owned by 20001 with mode 0600
cat > "${WS}/sites/site1/public/cache_seed.php" <<'PHP'
<?php
file_put_contents('/tmp/site1_only.php', '<?php return "ONLY_SITE1";');
chmod('/tmp/site1_only.php', 0600);
touch('/tmp/site1_only.php', time() - 10);
$v = include '/tmp/site1_only.php';
echo "seeded=" . $v . " cached=" . (opcache_is_script_cached('/tmp/site1_only.php') ? 'yes' : 'no');
PHP

cat > "${WS}/sites/site2/public/cache_probe.php" <<'PHP'
<?php
$v = @include '/tmp/site1_only.php';
echo "site2_include=" . ($v === false ? "DENIED" : $v);
PHP

echo "=== Starting PHP-FPM + Nginx (port ${NGINX_PORT}) ==="
docker compose -f "${SCRIPT_DIR}/compose.yaml" up -d

for i in $(seq 1 30); do
  if curl -fsS -H "Host: site1.local" "http://127.0.0.1:${NGINX_PORT}/__woodev_ping" 2>/dev/null | grep -q "pong"; then
    break
  fi
  sleep 0.5
done

echo ""
echo "=== SPK-02 RESULTS ==="

echo "[T1] Unix socket (site1, named user, 0660 owner 101:101) vs TCP (site2, numeric user 20002):"
echo "  site1 ping (unix sock): $(curl -fsS -H 'Host: site1.local' "http://127.0.0.1:${NGINX_PORT}/__woodev_ping")"
echo "  site1 info: $(curl -fsS -H 'Host: site1.local' "http://127.0.0.1:${NGINX_PORT}/info.php")"
echo "  site2 ping (tcp+numeric uid): $(curl -fsS -H 'Host: site2.local' "http://127.0.0.1:${NGINX_PORT}/__woodev_ping")"
echo "  site2 info: $(curl -fsS -H 'Host: site2.local' "http://127.0.0.1:${NGINX_PORT}/info.php")"
echo "  socket ls -l:"
docker compose -f "${SCRIPT_DIR}/compose.yaml" exec -T php ls -l /run/woodev-fpm/site1.sock

echo "[T2] open_basedir & OPcache validate_permission:"
echo "  site1 -> site2 open_basedir test: $(curl -fsS -H 'Host: site1.local' "http://127.0.0.1:${NGINX_PORT}/escape.php")"
echo "  site1 seeds /tmp/site1_only.php (0600) into OPcache: $(curl -fsS -H 'Host: site1.local' "http://127.0.0.1:${NGINX_PORT}/cache_seed.php")"
echo "  site2 tries to include /tmp/site1_only.php from OPcache: $(curl -fsS -H 'Host: site2.local' "http://127.0.0.1:${NGINX_PORT}/cache_probe.php")"

# Helper pipeline function: validate -> swap -> USR2 -> probe -> rollback
apply_pools_pipeline() {
  local probe_host="$1"
  local expect_probe="${2:-pong}"

  # 1. Validate staging config
  if ! docker compose -f "${SCRIPT_DIR}/compose.yaml" exec -T php php-fpm -t -y /etc/woodev-fpm/staging-fpm.conf >/tmp/spk02-fpm-t.log 2>&1; then
    echo "  [PIPELINE] php-fpm -t FAILED -> aborted before swap! Live config untouched."
    tail -n 3 /tmp/spk02-fpm-t.log | sed 's/^/    /'
    return 1
  fi
  echo "  [PIPELINE] php-fpm -t PASSED on staging."

  # 2. Backup live & swap staging -> live
  rm -rf "${WS}/fpm/backup/"*
  cp -a "${WS}/fpm/live/." "${WS}/fpm/backup/"
  rm -rf "${WS}/fpm/live/"*
  cp -a "${WS}/fpm/staging/." "${WS}/fpm/live/"

  # 3. Graceful reload USR2
  docker compose -f "${SCRIPT_DIR}/compose.yaml" kill -s USR2 php >/dev/null
  sleep 0.6

  # 4. Probe
  local got=""
  got="$(curl -fsS -m 3 -H "Host: ${probe_host}" "http://127.0.0.1:${NGINX_PORT}/__woodev_ping" 2>/dev/null || true)"
  if [[ "${got}" == "${expect_probe}" ]]; then
    echo "  [PIPELINE] Probe ${probe_host} -> '${got}' PASSED."
    return 0
  fi

  # 5. Rollback
  echo "  [PIPELINE] Probe ${probe_host} FAILED (got '${got}') -> ROLLBACK!"
  rm -rf "${WS}/fpm/live/"*
  cp -a "${WS}/fpm/backup/." "${WS}/fpm/live/"
  docker compose -f "${SCRIPT_DIR}/compose.yaml" kill -s USR2 php >/dev/null
  sleep 0.6
  echo "  [PIPELINE] Post-rollback site1 probe: $(curl -fsS -H 'Host: site1.local' "http://127.0.0.1:${NGINX_PORT}/__woodev_ping")"
  return 2
}

echo "[T3] Pipeline with INVALID pool config (syntax error):"
rm -rf "${WS}/fpm/staging/"*
cp -a "${WS}/fpm/live/." "${WS}/fpm/staging/"
cat > "${WS}/fpm/staging/broken.conf" <<'EOF'
[broken]
user = nonexistent_user_xyz
listen = /run/woodev-fpm/broken.sock
pm = invalid_pm_mode
EOF
apply_pools_pipeline "site1.local" || true
echo "  site1 still alive after rejected bad pool: $(curl -fsS -H 'Host: site1.local' "http://127.0.0.1:${NGINX_PORT}/__woodev_ping")"

echo "[T4] Pipeline with VALID syntax but FAILED probe -> automatic rollback:"
rm -rf "${WS}/fpm/staging/"*
cp -a "${WS}/fpm/live/." "${WS}/fpm/staging/"
# Change site1 ping.response to mismatch probe
sed -i 's/ping.response = pong/ping.response = broken_pong/' "${WS}/fpm/staging/site1.conf"
apply_pools_pipeline "site1.local" "pong" || true

echo "[T5] Graceful reload (kill -USR2 1) during in-flight 2s request:"
rm -rf "${WS}/fpm/staging/"*
cp -a "${WS}/fpm/live/." "${WS}/fpm/staging/"
# Add a 3rd pool cleanly while slow.php is in flight
cat > "${WS}/fpm/staging/site3.conf" <<'EOF'
[site3]
user = 20003
group = 20003
listen = /run/woodev-fpm/site3.sock
listen.owner = 101
listen.group = 101
listen.mode = 0660
pm = ondemand
pm.max_children = 2
pm.process_idle_timeout = 5s
EOF
curl -fsS -H "Host: site1.local" "http://127.0.0.1:${NGINX_PORT}/slow.php" > /tmp/spk02-slow.out &
SLOW_PID=$!
sleep 0.5
apply_pools_pipeline "site1.local" "pong"
wait "${SLOW_PID}"
echo "  in-flight slow.php result during USR2 reload: $(cat /tmp/spk02-slow.out)"

echo "[T6] Memory footprint: 2 pools vs 10 idle ondemand pools:"
# Wait >10s idle so ondemand children exit? Let's measure active first, then add 10 idle pools
echo "  Active (with site1/site2 workers warm): $(docker stats --no-stream --format '{{.MemUsage}}' woodev-test-gemini-spk02-php-1)"
rm -rf "${WS}/fpm/staging/"*
cp -a "${WS}/fpm/live/." "${WS}/fpm/staging/"
for n in $(seq 4 10); do
  uid=$((20000 + n))
  cat > "${WS}/fpm/staging/site${n}.conf" <<EOF
[site${n}]
user = ${uid}
group = ${uid}
listen = /run/woodev-fpm/site${n}.sock
listen.owner = 101
listen.group = 101
listen.mode = 0660
pm = ondemand
pm.max_children = 4
pm.process_idle_timeout = 5s
EOF
done
apply_pools_pipeline "site1.local" "pong"
sleep 12
echo "  Idle with 10 ondemand pools (after idle_timeout): $(docker stats --no-stream --format '{{.MemUsage}}' woodev-test-gemini-spk02-php-1)"
echo "  PHP-FPM processes while 10 pools idle:"
docker compose -f "${SCRIPT_DIR}/compose.yaml" exec -T php sh -c 'for p in /proc/[0-9]*/status; do grep -q "Name:.*php-fpm" "$p" 2>/dev/null && awk "/^(Name|Pid|VmRSS):/{printf \"%s \", \$0} END{print \"\"}" "$p" || true; done'

rm -f /tmp/spk02-fpm-t.log /tmp/spk02-slow.out
