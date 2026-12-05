#!/bin/sh
set -eu

# 1. Sync site users from mounted /etc/woodev-php/users (format: username:uid per line)
USERS_FILE="/etc/woodev-php/users"
if [ -f "$USERS_FILE" ]; then
    while IFS=: read -r uname uid _rest; do
        [ -z "$uname" ] && continue
        case "$uname" in \#*) continue ;; esac
        [ -z "$uid" ] && continue
        if ! getent group "$uid" >/dev/null 2>&1; then
            groupadd -g "$uid" "$uname" 2>/dev/null || true
        fi
        if ! getent passwd "$uid" >/dev/null 2>&1; then
            useradd -M -N -u "$uid" -g "$uid" -s /bin/bash -d /srv/sites "$uname" 2>/dev/null || true
        fi
    done < "$USERS_FILE"
fi

# 2. Trust WooDev Local CA if present in /etc/woodev-ca/rootCA.crt (ADR-014 / SPK-06)
if [ -f "/etc/woodev-ca/rootCA.crt" ]; then
    cp /etc/woodev-ca/rootCA.crt /usr/local/share/ca-certificates/woodev-root-ca.crt
    update-ca-certificates >/dev/null 2>&1 || true
fi

# 3. Enable Xdebug ONLY in dedicated -debug runtime profile (ADR-011 / SPK-03)
if [ "${WOODEV_XDEBUG_PROFILE:-0}" = "1" ] && [ -f "/usr/local/etc/php/xdebug.ini.disabled" ]; then
    {
        cat /usr/local/etc/php/xdebug.ini.disabled
        echo "xdebug.mode=debug,develop"
        echo "xdebug.start_with_request=trigger"
        echo "xdebug.client_host=host.docker.internal"
        echo "xdebug.client_port=9003"
        echo "xdebug.discover_client_host=0"
    } > /usr/local/etc/php/conf.d/99-woodev-xdebug.ini
else
    rm -f /usr/local/etc/php/conf.d/99-woodev-xdebug.ini
fi

# 4. Ensure shared FPM socket directory is traversable by nginx (UID 101)
mkdir -p /run/woodev-fpm
chmod 0755 /run/woodev-fpm || true

exec "$@"
