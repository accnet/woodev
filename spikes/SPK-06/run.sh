#!/usr/bin/env bash
# SPK-06: Local Go ECDSA P-256 CA + HTTPS Nginx + PHP container CA trust loopback (ADR-014)
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
WS="$(mktemp -d /tmp/woodev-spk06-ws.XXXXXX)"
HTTPS_PORT="$(python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1",0)); print(s.getsockname()[1]); s.close()')"

cleanup() {
  echo ""
  echo "=== Cleanup ==="
  docker compose -p woodev-test-gemini-spk06 -f "${WS}/compose.yaml" down -v --remove-orphans >/dev/null 2>&1 || true
  rm -rf "${WS}"
  echo "[OK] Cleaned up woodev-test-gemini-spk06."
}
trap cleanup EXIT

mkdir -p "${WS}/ca" "${WS}/nginx" "${WS}/sites/demo/public"

echo "=== [T1] Generate ECDSA P-256 CA + leaf cert (demo.localhost, demo.test) via Go ==="
go run "${SCRIPT_DIR}/gen_ca.go" "${WS}/ca" demo.localhost demo.test
echo "  ca.key permissions: $(stat -c '%a' "${WS}/ca/ca.key")"
openssl verify -CAfile "${WS}/ca/ca.crt" "${WS}/ca/site.crt"
openssl x509 -in "${WS}/ca/site.crt" -noout -subject -issuer -dates -ext subjectAltName

cat > "${WS}/nginx/demo.conf" <<EOF
server {
    listen ${HTTPS_PORT} ssl;
    listen [::]:${HTTPS_PORT} ssl;
    server_name demo.localhost demo.test;
    ssl_certificate /etc/woodev-ca/site.crt;
    ssl_certificate_key /etc/woodev-ca/site.key;
    ssl_protocols TLSv1.2 TLSv1.3;

    root /srv/sites/demo/public;
    location / {
        return 200 '{"https":true,"host":"\$host","tls":"\$ssl_protocol"}\n';
        add_header Content-Type application/json;
    }
}
EOF

cat > "${WS}/compose.yaml" <<EOF
name: woodev-test-gemini-spk06

services:
  nginx:
    image: nginx:1.27-alpine
    labels:
      dev.woodev.managed: "true"
      dev.woodev.spike: "SPK-06"
    volumes:
      - ${WS}/nginx:/etc/nginx/conf.d:ro
      - ${WS}/ca:/etc/woodev-ca:ro
    ports:
      - "127.0.0.1:${HTTPS_PORT}:${HTTPS_PORT}"
      - "[::1]:${HTTPS_PORT}:${HTTPS_PORT}"
    networks:
      spk06_net:
        aliases:
          - nginx
          - demo.localhost
          - demo.test

  php:
    image: php:8.3-fpm
    labels:
      dev.woodev.managed: "true"
      dev.woodev.spike: "SPK-06"
    volumes:
      - ${WS}/ca:/etc/woodev-ca:ro
    entrypoint: ["/bin/sh", "-c"]
    command:
      - |
        cp /etc/woodev-ca/ca.crt /usr/local/share/ca-certificates/woodev-local-ca.crt
        update-ca-certificates >/dev/null 2>&1
        exec php-fpm -F
    networks:
      - spk06_net

networks:
  spk06_net:
    labels:
      dev.woodev.managed: "true"
      dev.woodev.spike: "SPK-06"
EOF

echo ""
echo "=== [T2] Start HTTPS Nginx + PHP (port ${HTTPS_PORT}) ==="
docker compose -p woodev-test-gemini-spk06 -f "${WS}/compose.yaml" up -d >/dev/null
sleep 1.5

echo "[T3] Host curl with --cacert (strict TLS verification for https://demo.localhost:${HTTPS_PORT}/):"
curl -fsS --cacert "${WS}/ca/ca.crt" "https://demo.localhost:${HTTPS_PORT}/"

echo "[T4] PHP container HTTPS loopback (strict CURLOPT_SSL_VERIFYPEER=true + CURLOPT_CONNECT_TO):"
docker compose -p woodev-test-gemini-spk06 -f "${WS}/compose.yaml" exec -T php php -r "
\$ch = curl_init('https://demo.localhost:${HTTPS_PORT}/');
curl_setopt(\$ch, CURLOPT_RETURNTRANSFER, true);
curl_setopt(\$ch, CURLOPT_SSL_VERIFYPEER, true);
curl_setopt(\$ch, CURLOPT_SSL_VERIFYHOST, 2);
curl_setopt(\$ch, CURLOPT_CONNECT_TO, ['demo.localhost:${HTTPS_PORT}:nginx:${HTTPS_PORT}']);
\$body = curl_exec(\$ch);
\$err = curl_error(\$ch);
\$code = curl_getinfo(\$ch, CURLINFO_RESPONSE_CODE);
curl_close(\$ch);
echo (\$body !== false ? 'PASS code='.\$code.' body='.trim(\$body) : 'FAIL err='.\$err) . PHP_EOL;
if (\$body === false) exit(1);
"

echo "[T5] PHP container HTTPS to demo.test via Docker alias (strict TLS verification):"
docker compose -p woodev-test-gemini-spk06 -f "${WS}/compose.yaml" exec -T php php -r "
\$ch = curl_init('https://demo.test:${HTTPS_PORT}/');
curl_setopt(\$ch, CURLOPT_RETURNTRANSFER, true);
curl_setopt(\$ch, CURLOPT_SSL_VERIFYPEER, true);
\$body = curl_exec(\$ch);
\$err = curl_error(\$ch);
\$code = curl_getinfo(\$ch, CURLINFO_RESPONSE_CODE);
curl_close(\$ch);
echo (\$body !== false ? 'PASS code='.\$code.' body='.trim(\$body) : 'FAIL err='.\$err) . PHP_EOL;
if (\$body === false) exit(1);
"

echo "[T6] Check certutil.exe availability from WSL2 (read-only check, no store modification):"
if command -v certutil.exe >/dev/null 2>&1; then
  echo "  certutil.exe reachable at: $(command -v certutil.exe)"
else
  echo "  certutil.exe not in WSL PATH (check Windows interop / System32)"
fi
