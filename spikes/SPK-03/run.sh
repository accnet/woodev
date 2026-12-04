#!/usr/bin/env bash
# SPK-03: Xdebug per-pool override test + WP homepage req/s benchmark (ADR-011)
set -euo pipefail

WS="$(mktemp -d /tmp/woodev-spk03-ws.XXXXXX)"
WP_CACHE="/tmp/woodev-spk-wp-cache"
mkdir -p "${WS}/site" "${WS}/nginx" "${WS}/fpm" "${WS}/ini-off" "${WS}/ini-debug" "${WP_CACHE}"
setfacl -m "u:33:rwx,d:u:33:rwx" "${WS}/site"

HTTP_PORT="$(python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1",0)); print(s.getsockname()[1]); s.close()')"

cleanup() {
  echo ""
  echo "=== Cleanup ==="
  docker compose -p woodev-test-gemini-spk03 -f "${WS}/compose.yaml" exec -T php_plain rm -rf /srv/site >/dev/null 2>&1 || true
  docker compose -p woodev-test-gemini-spk03 -f "${WS}/compose.yaml" down -v --remove-orphans >/dev/null 2>&1 || true
  rm -rf "${WS}"
  echo "[OK] Cleaned up woodev-test-gemini-spk03."
}
trap cleanup EXIT

# Enable xdebug configs for test containers
cat > "${WS}/ini-off/99-xdebug.ini" <<'EOF'
zend_extension=xdebug
xdebug.mode=off
EOF

cat > "${WS}/ini-debug/99-xdebug.ini" <<'EOF'
zend_extension=xdebug
xdebug.mode=debug,develop
xdebug.start_with_request=trigger
xdebug.client_host=127.0.0.1
xdebug.client_port=9003
EOF

# Override [www] pool in php_xoff to test per-pool php_admin_value[xdebug.mode] and env[XDEBUG_MODE]
cat > "${WS}/fpm/www.conf" <<'EOF'
[www]
user = www-data
group = www-data
listen = 0.0.0.0:9000
pm = dynamic
pm.max_children = 8
pm.start_servers = 4
pm.min_spare_servers = 2
pm.max_spare_servers = 4
php_admin_value[xdebug.mode] = debug
env[XDEBUG_MODE] = debug
clear_env = no
EOF

cat > "${WS}/nginx/default.conf" <<'EOF'
server {
    listen 8080;
    root /srv/site;
    index index.php;

    location / { try_files $uri $uri/ /index.php?$args; }

    location ~ ^/mode-no-xdebug(/.*)$ {
        rewrite ^/mode-no-xdebug(/.*)$ $1 break;
        include fastcgi_params;
        fastcgi_param SCRIPT_FILENAME /srv/site/index.php;
        fastcgi_param REQUEST_URI /;
        fastcgi_pass php_plain:9000;
    }
    location ~ ^/mode-xdebug-off(/.*)$ {
        rewrite ^/mode-xdebug-off(/.*)$ $1 break;
        include fastcgi_params;
        fastcgi_param SCRIPT_FILENAME /srv/site/index.php;
        fastcgi_param REQUEST_URI /;
        fastcgi_pass php_xoff:9000;
    }
    location ~ ^/mode-xdebug-debug(/.*)$ {
        rewrite ^/mode-xdebug-debug(/.*)$ $1 break;
        include fastcgi_params;
        fastcgi_param SCRIPT_FILENAME /srv/site/index.php;
        fastcgi_param REQUEST_URI /;
        fastcgi_pass php_xdbg:9000;
    }
    location = /probe-xoff.php {
        include fastcgi_params;
        fastcgi_param SCRIPT_FILENAME /srv/site/probe.php;
        fastcgi_pass php_xoff:9000;
    }
    location = /probe-xdbg.php {
        include fastcgi_params;
        fastcgi_param SCRIPT_FILENAME /srv/site/probe.php;
        fastcgi_pass php_xdbg:9000;
    }
    location = /probe-plain.php {
        include fastcgi_params;
        fastcgi_param SCRIPT_FILENAME /srv/site/probe.php;
        fastcgi_pass php_plain:9000;
    }
}
EOF

cat > "${WS}/site/probe.php" <<'PHP'
<?php
echo json_encode([
    'ext_loaded' => extension_loaded('xdebug'),
    'ini_xdebug_mode' => ini_get('xdebug.mode'),
    'env_XDEBUG_MODE' => getenv('XDEBUG_MODE'),
    'xdebug_active_modes' => function_exists('xdebug_info') ? xdebug_info('mode') : [],
]);
PHP

cat > "${WS}/compose.yaml" <<EOF
name: woodev-test-gemini-spk03

services:
  mariadb:
    image: mariadb:11.4
    labels: { dev.woodev.managed: "true", dev.woodev.spike: "SPK-03" }
    environment:
      MARIADB_ROOT_PASSWORD: root
      MARIADB_DATABASE: wp_bench
    healthcheck:
      test: ["CMD", "healthcheck.sh", "--connect", "--innodb_initialized"]
      interval: 1s
      timeout: 2s
      retries: 30

  php_plain:
    image: woodev-test-gemini/php:8.3-spk08
    labels: { dev.woodev.managed: "true", dev.woodev.spike: "SPK-03" }
    volumes:
      - ${WS}/site:/srv/site
      - ${WP_CACHE}:/wp-cache

  php_xoff:
    image: woodev-test-gemini/php:8.3-spk08
    labels: { dev.woodev.managed: "true", dev.woodev.spike: "SPK-03" }
    volumes:
      - ${WS}/site:/srv/site
      - ${WS}/ini-off:/etc/woodev-xdebug:ro
      - ${WS}/fpm:/etc/woodev-fpm-override:ro
    entrypoint: ["/bin/sh", "-c"]
    command: ["cp /etc/woodev-xdebug/99-xdebug.ini /usr/local/etc/php/conf.d/ && cp /etc/woodev-fpm-override/www.conf /usr/local/etc/php-fpm.d/www.conf && exec php-fpm -F"]

  php_xdbg:
    image: woodev-test-gemini/php:8.3-spk08
    labels: { dev.woodev.managed: "true", dev.woodev.spike: "SPK-03" }
    volumes:
      - ${WS}/site:/srv/site
      - ${WS}/ini-debug:/etc/woodev-xdebug:ro
    entrypoint: ["/bin/sh", "-c"]
    command: ["cp /etc/woodev-xdebug/99-xdebug.ini /usr/local/etc/php/conf.d/ && exec php-fpm -F"]

  nginx:
    image: nginx:1.27-alpine
    labels: { dev.woodev.managed: "true", dev.woodev.spike: "SPK-03" }
    depends_on: [php_plain, php_xoff, php_xdbg]
    volumes:
      - ${WS}/site:/srv/site:ro
      - ${WS}/nginx:/etc/nginx/conf.d:ro
    ports:
      - "127.0.0.1:${HTTP_PORT}:8080"
EOF

echo "=== Starting SPK-03 stack (MariaDB + 3 PHP-FPM modes + Nginx on ${HTTP_PORT}) ==="
docker compose -p woodev-test-gemini-spk03 -f "${WS}/compose.yaml" up -d --wait

echo ""
echo "=== [T1] Can xdebug.mode be overridden per-pool (php_admin_value / env[XDEBUG_MODE])? ==="
echo "  php_plain (no xdebug): $(curl -fsS "http://127.0.0.1:${HTTP_PORT}/probe-plain.php")"
echo "  php_xoff  (ini=off + pool php_admin_value=debug + env=debug): $(curl -fsS "http://127.0.0.1:${HTTP_PORT}/probe-xoff.php")"
echo "  php_xdbg  (ini=debug,develop): $(curl -fsS "http://127.0.0.1:${HTTP_PORT}/probe-xdbg.php")"

echo ""
echo "=== [T2] Install real WordPress into /srv/site (cached zip in ${WP_CACHE}) ==="
docker compose -p woodev-test-gemini-spk03 -f "${WS}/compose.yaml" exec -T php_plain sh -c "
set -e
if [ ! -f /wp-cache/wp-latest.tar.gz ]; then
  curl -fsSL https://wordpress.org/latest.tar.gz -o /wp-cache/wp-latest.tar.gz
fi
tar -xzf /wp-cache/wp-latest.tar.gz --strip-components=1 -C /srv/site
cd /srv/site
wp --allow-root config create --dbname=wp_bench --dbuser=root --dbpass=root --dbhost=mariadb --skip-check
wp --allow-root core install --url='http://127.0.0.1:${HTTP_PORT}' --title='SPK03 Bench' --admin_user=admin --admin_password=benchpass --admin_email=dev@example.com --skip-email
"

echo ""
echo "=== [T3] Benchmark real WordPress homepage (120 reqs, concurrency=4, after 10 warmup reqs) ==="
python3 - "${HTTP_PORT}" <<'PY'
import concurrent.futures, sys, time, urllib.request

port = int(sys.argv[1])
modes = [
    ("1. No Xdebug loaded (default runtime)", f"http://127.0.0.1:{port}/mode-no-xdebug/"),
    ("2. Xdebug loaded + mode=off",          f"http://127.0.0.1:{port}/mode-xdebug-off/"),
    ("3. Xdebug loaded + mode=debug,develop",f"http://127.0.0.1:{port}/mode-xdebug-debug/"),
]

def fetch(url):
    t0 = time.perf_counter()
    with urllib.request.urlopen(url, timeout=15) as r:
        body = r.read()
        assert r.status == 200 and b"SPK03 Bench" in body, f"unexpected {r.status}"
    return (time.perf_counter() - t0) * 1000

results = []
for name, url in modes:
    for _ in range(10):
        fetch(url)
    t_start = time.perf_counter()
    with concurrent.futures.ThreadPoolExecutor(max_workers=4) as ex:
        lats = list(ex.map(lambda _: fetch(url), range(120)))
    elapsed = time.perf_counter() - t_start
    rps = 120 / elapsed
    avg_ms = sum(lats) / len(lats)
    lats.sort()
    p95_ms = lats[int(len(lats) * 0.95)]
    results.append((name, rps, avg_ms, p95_ms))
    print(f"  {name:42s} | {rps:6.1f} req/s | avg={avg_ms:5.1f}ms | p95={p95_ms:5.1f}ms")

base_rps = results[0][1]
for name, rps, avg_ms, p95_ms in results[1:]:
    delta = (rps - base_rps) / base_rps * 100
    print(f"  Delta vs No Xdebug -> {name}: {delta:+.1f}%")
PY
