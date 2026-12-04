#!/usr/bin/env bash
# SPK-04: Redis/Valkey per-site DB index + ACL isolation (ADR-010, R14)
set -euo pipefail

WS="$(mktemp -d /tmp/woodev-spk04-ws.XXXXXX)"
mkdir -p "${WS}/conf"

cleanup() {
  echo ""
  echo "=== Cleanup ==="
  docker compose -p woodev-test-gemini-spk04 -f "${WS}/compose.yaml" down -v --remove-orphans >/dev/null 2>&1 || true
  rm -rf "${WS}"
  echo "[OK] Cleaned up woodev-test-gemini-spk04."
}
trap cleanup EXIT

cat > "${WS}/conf/valkey.conf" <<'EOF'
databases 256
aclfile /etc/valkey/users.acl
save ""
appendonly no
maxmemory 128mb
maxmemory-policy allkeys-lru
EOF

# Note: +select is REQUIRED because phpredis/redis-cache calls SELECT <WP_REDIS_DATABASE> after AUTH!
# Combining per-site DB index + key prefix ~siteN:* + -@dangerous +flushdb +info -flushall
cat > "${WS}/conf/users.acl" <<'EOF'
user default off
user woodev_admin on >admin_secret_32chars_000000000001 ~* &* +@all
user site_1 on >site1_secret_32chars_00000000001 ~site1:* +@all -@dangerous +flushdb +info +client|setname -flushall
user site_2 on >site2_secret_32chars_00000000002 ~site2:* +@all -@dangerous +flushdb +info +client|setname -flushall
EOF

cat > "${WS}/compose.yaml" <<EOF
name: woodev-test-gemini-spk04

services:
  valkey:
    image: valkey/valkey:8-alpine
    labels:
      dev.woodev.managed: "true"
      dev.woodev.spike: "SPK-04"
    command: ["valkey-server", "/etc/valkey/valkey.conf"]
    volumes:
      - ${WS}/conf:/etc/valkey:ro
    healthcheck:
      test: ["CMD", "valkey-cli", "--user", "woodev_admin", "--pass", "admin_secret_32chars_000000000001", "PING"]
      interval: 1s
      timeout: 2s
      retries: 15
EOF

echo "=== Starting valkey/valkey:8-alpine ==="
docker compose -p woodev-test-gemini-spk04 -f "${WS}/compose.yaml" up -d --wait

vcli() {
  docker compose -p woodev-test-gemini-spk04 -f "${WS}/compose.yaml" exec -T -e REDISCLI_AUTH="$2" valkey \
    valkey-cli --no-auth-warning --user "$1" "${@:3}"
}

echo ""
echo "=== SPK-04 TEST MATRIX (Valkey 8 + ACL + DB index) ==="

echo "[T0] Valkey version & databases:"
vcli woodev_admin admin_secret_32chars_000000000001 INFO server | grep -E '^(valkey_version|redis_version):'
vcli woodev_admin admin_secret_32chars_000000000001 CONFIG GET databases

echo "[T1] Unauthenticated / default user rejected:"
echo "  anonymous PING: $(docker compose -p woodev-test-gemini-spk04 -f "${WS}/compose.yaml" exec -T valkey valkey-cli PING 2>&1 || true)"

echo "[T2] Site A (site_1, DB 1, prefix site1:) & Site B (site_2, DB 2, prefix site2:) write/read:"
echo "  site_1 SET DB1 site1:wp:opt:home: $(vcli site_1 site1_secret_32chars_00000000001 -n 1 SET site1:wp:opt:home 'http://site1.localhost:8080')"
echo "  site_2 SET DB2 site2:wp:opt:home: $(vcli site_2 site2_secret_32chars_00000000002 -n 2 SET site2:wp:opt:home 'http://site2.localhost:8080')"
echo "  site_1 GET DB1 site1:wp:opt:home: $(vcli site_1 site1_secret_32chars_00000000001 -n 1 GET site1:wp:opt:home)"
echo "  site_2 GET DB2 site2:wp:opt:home: $(vcli site_2 site2_secret_32chars_00000000002 -n 2 GET site2:wp:opt:home)"

echo "[T3] Cross-prefix isolation (site_1 tries reading site2: key even on DB 2):"
echo "  site_1 GET DB2 site2:wp:opt:home: $(vcli site_1 site1_secret_32chars_00000000001 -n 2 GET site2:wp:opt:home 2>&1 || true)"

echo "[T4] Dangerous commands blocked for site_1:"
echo "  site_1 FLUSHALL: $(vcli site_1 site1_secret_32chars_00000000001 -n 1 FLUSHALL 2>&1 || true)"
echo "  site_1 CONFIG GET *: $(vcli site_1 site1_secret_32chars_00000000001 -n 1 CONFIG GET '*' 2>&1 || true)"
echo "  site_1 SHUTDOWN: $(vcli site_1 site1_secret_32chars_00000000001 -n 1 SHUTDOWN 2>&1 || true)"
echo "  site_1 DEBUG SEGFAULT: $(vcli site_1 site1_secret_32chars_00000000001 -n 1 DEBUG SEGFAULT 2>&1 || true)"

echo "[T5] Site A runs FLUSHDB on DB 1 (simulating WP Admin 'Flush Cache' / wp cache flush) -> Site B untouched:"
echo "  site_1 FLUSHDB (DB 1): $(vcli site_1 site1_secret_32chars_00000000001 -n 1 FLUSHDB)"
echo "  site_1 GET DB1 after flush: '$(vcli site_1 site1_secret_32chars_00000000001 -n 1 GET site1:wp:opt:home)'"
echo "  site_2 GET DB2 after site_1 flush: '$(vcli site_2 site2_secret_32chars_00000000002 -n 2 GET site2:wp:opt:home)'"

echo "[T6] Dynamic ACL LOAD without restarting container (adding site_3 live):"
CID_BEFORE="$(docker compose -p woodev-test-gemini-spk04 -f "${WS}/compose.yaml" ps -q valkey)"
cat >> "${WS}/conf/users.acl" <<'EOF'
user site_3 on >site3_secret_32chars_00000000003 ~site3:* +@all -@dangerous +flushdb +info +client|setname -flushall
EOF
echo "  ACL LOAD result: $(vcli woodev_admin admin_secret_32chars_000000000001 ACL LOAD)"
CID_AFTER="$(docker compose -p woodev-test-gemini-spk04 -f "${WS}/compose.yaml" ps -q valkey)"
echo "  valkey CID unchanged: $( [[ "${CID_BEFORE}" == "${CID_AFTER}" ]] && echo PASS || echo FAIL )"
echo "  site_3 SET/GET DB3: $(vcli site_3 site3_secret_32chars_00000000003 -n 3 SET site3:hello world) / $(vcli site_3 site3_secret_32chars_00000000003 -n 3 GET site3:hello)"
echo "  site_2 DB2 still intact after ACL LOAD: $(vcli site_2 site2_secret_32chars_00000000002 -n 2 GET site2:wp:opt:home)"
echo "  valkey RAM usage: $(docker stats --no-stream --format '{{.MemUsage}}' woodev-test-gemini-spk04-valkey-1)"
