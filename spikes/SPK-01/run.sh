#!/usr/bin/env bash
# SPK-01: Complete test matrix for ADR-004 (Per-site container UID + POSIX default ACL on host ext4 bind mount)
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
HOST_UID="$(id -u)"
SITE1_UID=20001
SITE2_UID=20002

WS="$(mktemp -d /tmp/woodev-spk01-ws.XXXXXX)"
EXT_SRC="$(mktemp -d /tmp/woodev-spk01-src.XXXXXX)"

read -r FPM_PORT_1 FPM_PORT_2 < <(python3 -c '
import socket
s1, s2 = socket.socket(), socket.socket()
s1.bind(("127.0.0.1", 0)); s2.bind(("127.0.0.1", 0))
print(s1.getsockname()[1], s2.getsockname()[1])
s1.close(); s2.close()
')

export SPIKE_WS="${WS}"
export FPM_PORT_1 FPM_PORT_2

cleanup() {
  echo ""
  echo "=== Cleanup ==="
  docker compose -f "${SCRIPT_DIR}/compose.yaml" exec -T -u 0 php rm -rf /srv/sites/site1 /srv/sites/site2 >/dev/null 2>&1 || true
  docker compose -f "${SCRIPT_DIR}/compose.yaml" down -v --remove-orphans >/dev/null 2>&1 || true
  rm -rf "${WS}" "${EXT_SRC}"
  echo "[OK] Cleaned up project woodev-test-gemini-spk01 and temp dirs."
}
trap cleanup EXIT

apply_site_acl() {
  local dir="$1"
  local suid="$2"
  chmod 0700 "${dir}"
  setfacl -R -b "${dir}"
  setfacl -R -m "u:${HOST_UID}:rwX,u:${suid}:rwX,g::---,o::---,m::rwx" "${dir}"
  setfacl -R -d -m "u:${HOST_UID}:rwX,u:${suid}:rwX,g::---,o::---,m::rwx" "${dir}"
}

mkdir -p "${WS}/sites/site1/public" "${WS}/sites/site2/public"
chmod 0711 "${WS}" "${WS}/sites"
apply_site_acl "${WS}/sites/site1" "${SITE1_UID}"
apply_site_acl "${WS}/sites/site2" "${SITE2_UID}"

cat > "${WS}/sites/site1/public/test.php" <<'PHP'
<?php
$action = $_GET['action'] ?? 'whoami';
$base = '/srv/sites/site1/public';
if ($action === 'whoami') {
    echo "uid=" . posix_geteuid() . " gid=" . posix_getegid() . " umask=" . sprintf("%04o", umask());
} elseif ($action === 'wp_install_0755') {
    mkdir("$base/wp-content/uploads-0755/2026/12", 0755, true);
    file_put_contents("$base/wp-content/uploads-0755/2026/12/photo.jpg", "jpeg-bytes");
    echo "OK";
} elseif ($action === 'wp_install_inherit') {
    // WordPress wp_mkdir_p() / FS_CHMOD_DIR formula: (fileperms(ABSPATH) & 0777 | 0755)
    $st = stat($base);
    $dirPerms = ($st['mode'] & 0777) | 0755;
    mkdir("$base/wp-content-wp/uploads/2026/12", $dirPerms, true);
    file_put_contents("$base/wp-content-wp/uploads/2026/12/photo.jpg", "jpeg-bytes");
    echo "OK perms=" . sprintf("%04o", $dirPerms);
} elseif ($action === 'rw_file') {
    $rel = $_GET['rel'] ?? '';
    $path = "$base/$rel";
    $content = @file_get_contents($path);
    $r = ($content !== false) ? "R:OK" : "R:FAIL";
    $w = (@file_put_contents($path, ($content ?: '') . "\n// php-appended") !== false) ? "W:OK" : "W:FAIL";
    echo "$r $w";
} elseif ($action === 'cross_site') {
    $r = @file_get_contents('/srv/sites/site2/public/secret.txt');
    $w = @file_put_contents('/srv/sites/site2/public/pwn.txt', 'x');
    echo "read=" . ($r === false ? "DENIED" : "ALLOWED") . " write=" . ($w === false ? "DENIED" : "ALLOWED");
} elseif ($action === 'php_chmod_0700_dir') {
    mkdir("$base/locked-by-php", 0700, true);
    file_put_contents("$base/locked-by-php/inside.txt", "secret");
    chmod("$base/locked-by-php/inside.txt", 0600);
    echo "OK";
}
PHP

cat > "${WS}/sites/site2/public/secret.txt" <<'TXT'
site2-top-secret
TXT

echo "=== Starting PHP-FPM container (ports ${FPM_PORT_1}, ${FPM_PORT_2}) ==="
docker compose -f "${SCRIPT_DIR}/compose.yaml" up -d >/dev/null

for i in $(seq 1 30); do
  if python3 "${SCRIPT_DIR}/fcgi_call.py" "${FPM_PORT_1}" /srv/sites/site1/public/test.php "action=whoami" 2>/dev/null | grep -q "uid=20001"; then
    break
  fi
  sleep 0.5
done

echo ""
echo "=== SPK-01 FULL TEST MATRIX ==="

echo "[T0] Pool identity & umask:"
echo "  site1: $(python3 "${SCRIPT_DIR}/fcgi_call.py" "${FPM_PORT_1}" /srv/sites/site1/public/test.php "action=whoami")"

echo "[T1a] PHP mkdir(..., 0755) -> host edit/create/delete:"
echo "  php create: $(python3 "${SCRIPT_DIR}/fcgi_call.py" "${FPM_PORT_1}" /srv/sites/site1/public/test.php "action=wp_install_0755")"
echo "  dir ACL (uploads-0755/2026/12): $(getfacl -p "${WS}/sites/site1/public/wp-content/uploads-0755/2026/12" | grep -E '^(user:accnet|mask:)' | tr '\n' ' ')"
echo "  host edit photo.jpg: $( (echo "edit" >> "${WS}/sites/site1/public/wp-content/uploads-0755/2026/12/photo.jpg" 2>/dev/null && echo PASS) || echo FAIL )"
echo "  host create new file in php dir: $( (touch "${WS}/sites/site1/public/wp-content/uploads-0755/2026/12/new.txt" 2>/dev/null && echo PASS) || echo FAIL )"
echo "  host delete photo.jpg: $( (rm "${WS}/sites/site1/public/wp-content/uploads-0755/2026/12/photo.jpg" 2>/dev/null && echo PASS) || echo FAIL )"

echo "[T1b] WordPress wp_mkdir_p() / FS_CHMOD_DIR (inherits parent mode & 0777 | 0755 = 0775) -> host edit/create/delete:"
echo "  php create: $(python3 "${SCRIPT_DIR}/fcgi_call.py" "${FPM_PORT_1}" /srv/sites/site1/public/test.php "action=wp_install_inherit")"
echo "  dir ACL (wp-content-wp/uploads/2026/12): $(getfacl -p "${WS}/sites/site1/public/wp-content-wp/uploads/2026/12" | grep -E '^(user:accnet|mask:)' | tr '\n' ' ')"
echo "  host edit photo.jpg: $( (echo "edit" >> "${WS}/sites/site1/public/wp-content-wp/uploads/2026/12/photo.jpg" 2>/dev/null && echo PASS) || echo FAIL )"
echo "  host create new file in php dir: $( (touch "${WS}/sites/site1/public/wp-content-wp/uploads/2026/12/new.txt" 2>/dev/null && echo PASS) || echo FAIL )"
echo "  host delete photo.jpg: $( (rm "${WS}/sites/site1/public/wp-content-wp/uploads/2026/12/photo.jpg" 2>/dev/null && echo PASS) || echo FAIL )"

echo "[T2] VS Code Remote WSL save:"
echo "<?php // direct" > "${WS}/sites/site1/public/vscode-direct.php"
echo "  direct write -> PHP: $(python3 "${SCRIPT_DIR}/fcgi_call.py" "${FPM_PORT_1}" /srv/sites/site1/public/test.php "action=rw_file&rel=vscode-direct.php")"
tmpf="${WS}/sites/site1/public/.vscode-atomic.tmp"
echo "<?php // atomic" > "${tmpf}"
mv "${tmpf}" "${WS}/sites/site1/public/vscode-atomic.php"
echo "  atomic tmp+rename (same dir) -> PHP: $(python3 "${SCRIPT_DIR}/fcgi_call.py" "${FPM_PORT_1}" /srv/sites/site1/public/test.php "action=rw_file&rel=vscode-atomic.php")"
ext_tmp="$(mktemp /tmp/vscode-ext.XXXXXX)"
echo "<?php // from /tmp" > "${ext_tmp}"
mv "${ext_tmp}" "${WS}/sites/site1/public/vscode-from-tmp.php"
echo "  atomic mv from /tmp -> PHP: $(python3 "${SCRIPT_DIR}/fcgi_call.py" "${FPM_PORT_1}" /srv/sites/site1/public/test.php "action=rw_file&rel=vscode-from-tmp.php")"

echo "[T3] git checkout / git stash on host -> PHP rw:"
(
  cd "${WS}/sites/site1/public"
  git init -q && git config user.name test && git config user.email test@example.com
  echo "v1" > tracked.php && git add tracked.php && git commit -q -m "v1"
  git checkout -q -b feat && echo "v2" > tracked.php && echo "new" > branch-only.php
  git add tracked.php branch-only.php && git commit -q -m "v2"
  echo "wip" >> tracked.php && git stash -q
  git checkout -q master 2>/dev/null || git checkout -q main
  git checkout -q feat && git stash pop -q
)
echo "  git tracked.php -> PHP: $(python3 "${SCRIPT_DIR}/fcgi_call.py" "${FPM_PORT_1}" /srv/sites/site1/public/test.php "action=rw_file&rel=tracked.php")"
echo "  git branch-only.php -> PHP: $(python3 "${SCRIPT_DIR}/fcgi_call.py" "${FPM_PORT_1}" /srv/sites/site1/public/test.php "action=rw_file&rel=branch-only.php")"

echo "[T4] Simulated composer install on host -> PHP rw:"
mkdir -p "${WS}/sites/site1/public/vendor/acme/pkg/src"
echo "<?php class A {}" > "${WS}/sites/site1/public/vendor/acme/pkg/src/A.php"
echo "  composer vendor file -> PHP: $(python3 "${SCRIPT_DIR}/fcgi_call.py" "${FPM_PORT_1}" /srv/sites/site1/public/test.php "action=rw_file&rel=vendor/acme/pkg/src/A.php")"

echo "[T5] unzip, cp -a, rsync -a into site -> PHP rw:"
mkdir -p "${EXT_SRC}/pkg/sub"
echo "from-archive" > "${EXT_SRC}/pkg/sub/file.txt"
chmod 0644 "${EXT_SRC}/pkg/sub/file.txt"
(cd "${EXT_SRC}" && python3 -c 'import zipfile; z=zipfile.ZipFile("pkg.zip","w"); z.write("pkg/sub/file.txt"); z.close()')
unzip -q "${EXT_SRC}/pkg.zip" -d "${WS}/sites/site1/public/from-unzip"
echo "  unzip -> PHP: $(python3 "${SCRIPT_DIR}/fcgi_call.py" "${FPM_PORT_1}" /srv/sites/site1/public/test.php "action=rw_file&rel=from-unzip/pkg/sub/file.txt")"
cp -a "${EXT_SRC}/pkg" "${WS}/sites/site1/public/from-cp-a"
echo "  cp -a -> PHP: $(python3 "${SCRIPT_DIR}/fcgi_call.py" "${FPM_PORT_1}" /srv/sites/site1/public/test.php "action=rw_file&rel=from-cp-a/sub/file.txt")"
rsync -a "${EXT_SRC}/pkg/" "${WS}/sites/site1/public/from-rsync-a/"
echo "  rsync -a -> PHP: $(python3 "${SCRIPT_DIR}/fcgi_call.py" "${FPM_PORT_1}" /srv/sites/site1/public/test.php "action=rw_file&rel=from-rsync-a/sub/file.txt")"

echo "[T6] chmod 644 narrows ACL mask & fix-permissions behavior:"
echo "before-chmod" > "${WS}/sites/site1/public/chmod-test.php"
chmod 0644 "${WS}/sites/site1/public/chmod-test.php"
echo "  after chmod 644 -> PHP: $(python3 "${SCRIPT_DIR}/fcgi_call.py" "${FPM_PORT_1}" /srv/sites/site1/public/test.php "action=rw_file&rel=chmod-test.php")"
echo "  host setfacl on host-owned chmod-test.php: $( (setfacl -m "u:${HOST_UID}:rwX,u:${SITE1_UID}:rwX,m::rwx" "${WS}/sites/site1/public/chmod-test.php" 2>/dev/null && echo PASS) || echo FAIL )"
echo "  after host setfacl on host-owned file -> PHP: $(python3 "${SCRIPT_DIR}/fcgi_call.py" "${FPM_PORT_1}" /srv/sites/site1/public/test.php "action=rw_file&rel=chmod-test.php")"
echo "  host setfacl on PHP-owned uploads-0755 dir: $( (setfacl -m "u:${HOST_UID}:rwX,m::rwx" "${WS}/sites/site1/public/wp-content/uploads-0755/2026/12" 2>/dev/null && echo PASS) || echo "FAIL (EPERM - non-owner cannot setfacl on host)" )"
echo "  check if setfacl installed in php:8.3-fpm: $(docker compose -f "${SCRIPT_DIR}/compose.yaml" exec -T -u 0 php sh -c 'command -v setfacl || echo NOT_INSTALLED')"
docker compose -f "${SCRIPT_DIR}/compose.yaml" exec -T -u 20001 php chmod -R g+rwX /srv/sites/site1/public/wp-content/uploads-0755
echo "  after container UID 20001 'chmod -R g+rwX' -> host delete photo.jpg: $( (rm "${WS}/sites/site1/public/wp-content/uploads-0755/2026/12/photo.jpg" 2>/dev/null && echo PASS) || echo FAIL )"

echo "[T7] Cross-site isolation (UID 20001 accessing site2 UID 20002):"
echo "  via PHP-FPM (open_basedir): $(python3 "${SCRIPT_DIR}/fcgi_call.py" "${FPM_PORT_1}" /srv/sites/site1/public/test.php "action=cross_site")"
echo "  via OS FS directly (docker exec -u 20001, no open_basedir):"
echo "    FS read site2: $( (docker compose -f "${SCRIPT_DIR}/compose.yaml" exec -T -u 20001 php cat /srv/sites/site2/public/secret.txt >/dev/null 2>&1 && echo "ALLOWED (FAIL)") || echo "DENIED (PASS)" )"
echo "    FS write site2: $( (docker compose -f "${SCRIPT_DIR}/compose.yaml" exec -T -u 20001 php sh -c 'echo x > /srv/sites/site2/public/pwn.txt' >/dev/null 2>&1 && echo "ALLOWED (FAIL)") || echo "DENIED (PASS)" )"

echo "[T8] Delete site from host (UID 1000):"
echo "  php create 0700 dir: $(python3 "${SCRIPT_DIR}/fcgi_call.py" "${FPM_PORT_1}" /srv/sites/site1/public/test.php "action=php_chmod_0700_dir")"
echo "  host rm -rf wp-content-wp (clean 0775 tree): $( (rm -rf "${WS}/sites/site1/public/wp-content-wp" 2>/dev/null && echo PASS) || echo FAIL )"
echo "  host rm -rf locked-by-php (0700 dir): $( (rm -rf "${WS}/sites/site1/public/locked-by-php" 2>/dev/null && echo PASS) || echo "FAIL (needs UID 20001 helper)" )"
# Restore ACL mask on all PHP-owned dirs (wp-content + locked-by-php) via container UID 20001, then delete entire site from host!
docker compose -f "${SCRIPT_DIR}/compose.yaml" exec -T -u 20001 php chmod -R u+rwX,g+rwX /srv/sites/site1/public/wp-content /srv/sites/site1/public/locked-by-php
echo "  after UID 20001 chmod g+rwX -> host rm -rf entire site1: $( (rm -rf "${WS}/sites/site1" 2>/dev/null && echo PASS) || echo FAIL )"

echo "[T9] Detect /mnt/c unsupported:"
mnt_fstype="$(df -T /mnt/c | awk 'NR==2{print $2}')"
echo "  /mnt/c fstype=${mnt_fstype} -> rejected: $( [[ "${mnt_fstype}" == "9p" || "${mnt_fstype}" == "drvfs" ]] && echo PASS || echo FAIL )"
