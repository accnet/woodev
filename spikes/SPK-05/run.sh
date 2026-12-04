#!/usr/bin/env bash
# SPK-05: Networking, .localhost loopback, dynamic aliases, and ports on WSL2 (ADR-009, ADR-016)
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
WS="$(mktemp -d /tmp/woodev-spk05-ws.XXXXXX)"

# Pick a random free local port (same port inside nginx and on host 127.0.0.1)
HTTP_PORT="$(python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1",0)); print(s.getsockname()[1]); s.close()')"
export SPIKE_WS="${WS}"
export HTTP_PORT

cleanup() {
  echo ""
  echo "=== Cleanup ==="
  docker compose -f "${SCRIPT_DIR}/compose.yaml" down -v --remove-orphans >/dev/null 2>&1 || true
  rm -rf "${WS}"
  echo "[OK] Cleaned up woodev-test-gemini-spk05."
}
trap cleanup EXIT

mkdir -p "${WS}/nginx" "${WS}/sites/shop/public"

cat > "${WS}/nginx/shop.conf" <<EOF
server {
    listen ${HTTP_PORT};
    listen [::]:${HTTP_PORT};
    server_name shop.localhost shop.test newsite.test newsite.localhost;
    root /srv/sites/shop/public;
    index index.php;

    location / {
        try_files \$uri \$uri/ /index.php?\$args;
    }

    location ~ \.php$ {
        include fastcgi_params;
        fastcgi_param SCRIPT_FILENAME \$document_root\$fastcgi_script_name;
        fastcgi_pass php:9000;
    }
}
EOF

cat > "${WS}/sites/shop/public/index.php" <<'PHP'
<?php
header('Content-Type: application/json');
echo json_encode([
    'ok' => true,
    'http_host' => $_SERVER['HTTP_HOST'] ?? '',
    'server_port' => $_SERVER['SERVER_PORT'] ?? '',
    'remote_addr' => $_SERVER['REMOTE_ADDR'] ?? '',
    'uri' => $_SERVER['REQUEST_URI'] ?? '',
]);
PHP

cat > "${WS}/sites/shop/public/loopback_test.php" <<'PHP'
<?php
$port = getenv('TEST_PORT') ?: '8080';
$mode = $argv[1] ?? 'all';
$cv = curl_version();
echo "libcurl=" . $cv['version'] . " php=" . PHP_VERSION . "\n";

function run_curl(string $url, array $connectTo = []): string {
    $ch = curl_init($url);
    curl_setopt($ch, CURLOPT_RETURNTRANSFER, true);
    curl_setopt($ch, CURLOPT_TIMEOUT, 3);
    if ($connectTo) {
        curl_setopt($ch, CURLOPT_CONNECT_TO, $connectTo);
    }
    $body = curl_exec($ch);
    $err = curl_error($ch);
    $code = curl_getinfo($ch, CURLINFO_RESPONSE_CODE);
    $ip = curl_getinfo($ch, CURLINFO_PRIMARY_IP);
    curl_close($ch);
    if ($body === false) {
        return "FAIL ip={$ip} err={$err}";
    }
    return "PASS code={$code} ip={$ip} body={$body}";
}

if ($mode === 'all') {
    echo "DNS gethostbyname(shop.localhost)=" . gethostbyname('shop.localhost') . "\n";
    echo "DNS gethostbyname(shop.test)=" . gethostbyname('shop.test') . "\n";
    echo "[raw .localhost] " . run_curl("http://shop.localhost:{$port}/health") . "\n";
    echo "[raw .test]      " . run_curl("http://shop.test:{$port}/health") . "\n";
    echo "[CONNECT_TO .localhost] " . run_curl(
        "http://shop.localhost:{$port}/health",
        ["shop.localhost:{$port}:nginx:{$port}"]
    ) . "\n";
} elseif ($mode === 'newsite') {
    echo "DNS gethostbyname(newsite.test)=" . gethostbyname('newsite.test') . "\n";
    echo "[dynamic alias newsite.test] " . run_curl("http://newsite.test:{$port}/health") . "\n";
    echo "[CONNECT_TO newsite.localhost] " . run_curl(
        "http://newsite.localhost:{$port}/health",
        ["newsite.localhost:{$port}:nginx:{$port}"]
    ) . "\n";
}
PHP

echo "=== Starting Nginx + PHP on matching port ${HTTP_PORT}:${HTTP_PORT} ==="
docker compose -f "${SCRIPT_DIR}/compose.yaml" up -d >/dev/null
sleep 1
docker compose -f "${SCRIPT_DIR}/compose.yaml" ps
docker compose -f "${SCRIPT_DIR}/compose.yaml" logs nginx || true

echo ""
echo "=== SPK-05 RESULTS ==="

echo "[T0] WSL2 networking info:"
echo "  /etc/wsl.conf:"
cat /etc/wsl.conf 2>/dev/null | sed 's/^/    /' || true
echo "  default route: $(ip route show default 2>/dev/null || true)"

echo "[T1] Host resolution of *.localhost on AlmaLinux 9.8 WSL2:"
echo "  getent ahosts shop.localhost:"
getent ahosts shop.localhost | sed 's/^/    /' || true
echo "  curl -4 http://shop.localhost:${HTTP_PORT}/ : $(curl -4 -fsS -m 3 "http://shop.localhost:${HTTP_PORT}/" 2>&1 || echo 'FAILED')"
echo "  curl (default) http://shop.localhost:${HTTP_PORT}/ : $(curl -fsS -m 3 "http://shop.localhost:${HTTP_PORT}/" 2>&1 || echo 'FAILED')"

echo "[T2] PHP/libcurl loopback inside container (R19 verification + CURLOPT_CONNECT_TO fix):"
docker compose -f "${SCRIPT_DIR}/compose.yaml" exec -T -e TEST_PORT="${HTTP_PORT}" php php /srv/sites/shop/public/loopback_test.php all

echo "[T3] Dynamic network alias update WITHOUT recreating nginx container:"
NET_NAME="woodev-test-gemini-spk05_woodev_spk05_net"
NGINX_CID_BEFORE="$(docker compose -f "${SCRIPT_DIR}/compose.yaml" ps -q nginx)"
NGINX_PID_BEFORE="$(docker inspect -f '{{.State.Pid}}' "${NGINX_CID_BEFORE}")"
docker network disconnect "${NET_NAME}" "${NGINX_CID_BEFORE}"
docker network connect \
  --alias nginx \
  --alias shop.localhost \
  --alias shop.test \
  --alias newsite.localhost \
  --alias newsite.test \
  "${NET_NAME}" "${NGINX_CID_BEFORE}"
NGINX_CID_AFTER="$(docker compose -f "${SCRIPT_DIR}/compose.yaml" ps -q nginx)"
NGINX_PID_AFTER="$(docker inspect -f '{{.State.Pid}}' "${NGINX_CID_AFTER}")"
echo "  nginx container ID unchanged: $( [[ "${NGINX_CID_BEFORE}" == "${NGINX_CID_AFTER}" ]] && echo PASS || echo FAIL )"
echo "  nginx PID unchanged (${NGINX_PID_BEFORE} == ${NGINX_PID_AFTER}): $( [[ "${NGINX_PID_BEFORE}" == "${NGINX_PID_AFTER}" ]] && echo PASS || echo FAIL )"
docker compose -f "${SCRIPT_DIR}/compose.yaml" exec -T -e TEST_PORT="${HTTP_PORT}" php php /srv/sites/shop/public/loopback_test.php newsite

echo "[T4] Headless Chromium (Playwright) zero-config resolution of http://shop.localhost:${HTTP_PORT}/:"
NODE_PATH="/home/accnet/woodev/e2e/node_modules" node -e "
const { chromium } = require('playwright');
(async () => {
  const b = await chromium.launch();
  const p = await b.newPage();
  const resp = await p.goto('http://shop.localhost:${HTTP_PORT}/', { timeout: 10000 });
  const txt = await p.textContent('body');
  console.log('  Chromium status=' + resp.status() + ' body=' + txt);
  await b.close();
})().catch(e => { console.error('  Chromium FAIL:', e.message); process.exit(1); });
"
