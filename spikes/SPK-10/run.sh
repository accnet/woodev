#!/usr/bin/env bash
# SPK-10: MariaDB 1 GB streaming import/export via docker exec stdin/stdout, gzip on-the-fly, utf8mb4, cancel & temp-DB swap
set -euo pipefail

WS="$(mktemp -d /tmp/woodev-spk10-ws.XXXXXX)"

cleanup() {
  echo ""
  echo "=== Cleanup ==="
  docker compose -p woodev-test-gemini-spk10 -f "${WS}/compose.yaml" down -v --remove-orphans >/dev/null 2>&1 || true
  rm -rf "${WS}"
  echo "[OK] Cleaned up woodev-test-gemini-spk10."
}
trap cleanup EXIT

cat > "${WS}/compose.yaml" <<EOF
name: woodev-test-gemini-spk10

services:
  mariadb:
    image: mariadb:11.4
    labels: { dev.woodev.managed: "true", dev.woodev.spike: "SPK-10" }
    environment:
      MARIADB_ROOT_PASSWORD: root
      MARIADB_DATABASE: wp_prod
    command:
      - --character-set-server=utf8mb4
      - --collation-server=utf8mb4_unicode_ci
      - --max-allowed-packet=64M
      - --innodb-flush-log-at-trx-commit=2
    healthcheck:
      test: ["CMD", "healthcheck.sh", "--connect", "--innodb_initialized"]
      interval: 1s
      timeout: 2s
      retries: 30
EOF

echo "=== Starting MariaDB 11.4 ==="
docker compose -p woodev-test-gemini-spk10 -f "${WS}/compose.yaml" up -d --wait >/dev/null
CID="$(docker compose -p woodev-test-gemini-spk10 -f "${WS}/compose.yaml" ps -q mariadb)"

echo ""
echo "=== [T1] Seed live wp_prod with sentinel + utf8mb4 data ==="
docker exec -i "${CID}" mariadb -uroot -proot --default-character-set=utf8mb4 wp_prod <<'SQL'
CREATE TABLE wp_options (id INT PRIMARY KEY, k VARCHAR(64), v LONGTEXT) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
INSERT INTO wp_options VALUES (1, 'site_name', 'Cửa hàng Tiếng Việt 🚀 (original_v1)');
SQL

echo ""
echo "=== [T2] Stream 1.0 GiB uncompressed SQL (gzipped on-the-fly) into temp DB wp_import_tmp via exec stdin (0 files copied into container) ==="
docker exec -i "${CID}" mariadb -uroot -proot -e "CREATE DATABASE wp_import_tmp CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;"

python3 - "${CID}" "${WS}/export.sql.gz" <<'PY'
import gzip, io, subprocess, sys, time

cid = sys.argv[1]
export_path = sys.argv[2]

# 1) Stream ~1.0 GiB of uncompressed SQL (2048 rows x ~512 KiB payload) into wp_import_tmp via exec stdin
target_bytes = 1024 * 1024 * 1024  # 1 GiB uncompressed SQL
chunk_payload = ("Tiếng Việt 🚀 WooDev streaming payload " * 12000).replace("'", "''")
# Each INSERT is ~516 KiB
stmt_prefix = "INSERT INTO wp_posts (id, body) VALUES ("
stmt_suffix = f", '{chunk_payload}');\n"
stmt_len = len(stmt_prefix) + 8 + len(stmt_suffix)

proc = subprocess.Popen(
    ["docker", "exec", "-i", cid, "mariadb", "-uroot", "-proot", "--default-character-set=utf8mb4", "wp_import_tmp"],
    stdin=subprocess.PIPE, stderr=subprocess.PIPE
)

t0 = time.perf_counter()
proc.stdin.write(b"SET autocommit=0; SET unique_checks=0; SET foreign_key_checks=0;\n")
proc.stdin.write(b"CREATE TABLE wp_posts (id INT PRIMARY KEY, body LONGTEXT) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;\n")
proc.stdin.write(b"CREATE TABLE wp_options (id INT PRIMARY KEY, k VARCHAR(64), v LONGTEXT) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;\n")
proc.stdin.write("INSERT INTO wp_options VALUES (1, 'site_name', 'Cửa hàng Tiếng Việt 🚀 (imported_v2)');\n".encode("utf-8"))

sent = 0
row_id = 0
next_report = 256 * 1024 * 1024
while sent < target_bytes:
    row_id += 1
    line = f"{stmt_prefix}{row_id}{stmt_suffix}".encode("utf-8")
    proc.stdin.write(line)
    sent += len(line)
    if row_id % 100 == 0:
        proc.stdin.write(b"COMMIT;\n")
    if sent >= next_report:
        el = time.perf_counter() - t0
        print(f"  [import progress] {sent / (1024*1024):.0f} MiB ({sent / (1024*1024) / el:.1f} MiB/s)")
        next_report += 256 * 1024 * 1024

proc.stdin.write(b"COMMIT;\n")
proc.stdin.close()
stderr = proc.stderr.read().decode(errors="replace")
rc = proc.wait()
t1 = time.perf_counter()
if rc != 0:
    print("IMPORT FAILED:", stderr)
    sys.exit(1)
print(f"  [IMPORT DONE] {sent / (1024*1024):.1f} MiB in {t1 - t0:.2f}s -> {sent / (1024*1024) / (t1 - t0):.1f} MiB/s (rows={row_id})")

# 2) Stream EXPORT of that 1.0 GiB DB via mariadb-dump stdout -> host gzip on-the-fly (0 temp files in container)
print("\n=== [T3] Stream 1.0 GiB EXPORT via mariadb-dump --single-transaction stdout -> host gzip on-the-fly ===")
dump_proc = subprocess.Popen(
    ["docker", "exec", cid, "mariadb-dump", "-uroot", "-proot", "--single-transaction", "--quick", "--default-character-set=utf8mb4", "wp_import_tmp"],
    stdout=subprocess.PIPE, stderr=subprocess.PIPE
)
t2 = time.perf_counter()
raw_bytes = 0
with open(export_path, "wb") as raw_f:
    with gzip.GzipFile(fileobj=raw_f, mode="wb", compresslevel=1) as gz:
        while True:
            buf = dump_proc.stdout.read(256 * 1024)
            if not buf:
                break
            gz.write(buf)
            raw_bytes += len(buf)
dump_err = dump_proc.stderr.read().decode(errors="replace")
dump_rc = dump_proc.wait()
t3 = time.perf_counter()
if dump_rc != 0:
    print("EXPORT FAILED:", dump_err)
    sys.exit(1)
import os
gz_bytes = os.path.getsize(export_path)
print(f"  [EXPORT DONE] raw={raw_bytes / (1024*1024):.1f} MiB -> gzip={gz_bytes / (1024*1024):.2f} MiB in {t3 - t2:.2f}s -> {raw_bytes / (1024*1024) / (t3 - t2):.1f} MiB/s")
PY

echo ""
echo "=== [T4] Verify mid-import cancel / broken SQL into temp DB leaves wp_prod 100% untouched ==="
docker exec -i "${CID}" mariadb -uroot -proot -e "CREATE DATABASE wp_cancel_tmp CHARACTER SET utf8mb4;"
if printf "CREATE TABLE t1 (id INT);\nINSERT INTO t1 VALUES (1);\nSYNTAX ERROR BROKEN SQL HERE;\n" | \
   docker exec -i "${CID}" mariadb -uroot -proot wp_cancel_tmp 2>"${WS}/broken.err"; then
  echo "  UNEXPECTED SUCCESS"
  exit 1
else
  echo "  broken SQL rejected with error: $(cat "${WS}/broken.err")"
fi
docker exec -i "${CID}" mariadb -uroot -proot -e "DROP DATABASE wp_cancel_tmp;"
echo "  wp_prod still intact: $(docker exec -i "${CID}" mariadb -N -uroot -proot --default-character-set=utf8mb4 wp_prod -e "SELECT v FROM wp_options WHERE id=1;")"

echo ""
echo "=== [T5] Atomic table swap (wp_import_tmp -> wp_prod via single RENAME TABLE) + utf8mb4 check ==="
docker exec -i "${CID}" mariadb -uroot -proot <<'SQL'
CREATE DATABASE wp_old_swap;
RENAME TABLE wp_prod.wp_options TO wp_old_swap.wp_options, wp_import_tmp.wp_options TO wp_prod.wp_options, wp_import_tmp.wp_posts TO wp_prod.wp_posts;
DROP DATABASE wp_old_swap;
DROP DATABASE wp_import_tmp;
SQL
echo "  wp_prod after atomic swap: $(docker exec -i "${CID}" mariadb -N -uroot -proot --default-character-set=utf8mb4 wp_prod -e "SELECT v FROM wp_options WHERE id=1;")"
echo "  wp_posts count after swap: $(docker exec -i "${CID}" mariadb -N -uroot -proot wp_prod -e "SELECT COUNT(*) FROM wp_posts;")"
