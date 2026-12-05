# WooDev — Local WordPress & WooCommerce Shared LEMP Development Panel

WooDev is a **single-binary, zero-sudo** local WordPress & WooCommerce development panel for Linux and WSL2.
It runs a **shared LEMP stack** (`nginx`, `php-fpm`, `mariadb`, `valkey`, `mailpit`) managed by Docker Compose, with **per-site non-root UID isolation + POSIX default ACLs** so both PHP-FPM and your host IDE can edit files seamlessly without `chmod 777` or root shells.

## Key Features (v0.1.0 MVP)

- **Single static Go binary** (`CGO_ENABLED=0`) with embedded Web UI (`templ`, HTMX, Tailwind CSS v4, xterm.js, Lucide icons) and pure-Go SQLite state (`modernc.org/sqlite`).
- **Zero-config `.localhost` domains** (default ports `8080` / `8443`, running cleanly alongside any host Nginx/MariaDB on `80` / `3306`) + optional `.test` hosts helper (`woodev hosts`).
- **One-click WordPress, WooCommerce & Blank PHP provisioning** with atomic config validation (`nginx -t`, `php-fpm -t`, `docker compose config`), automatic rollback on failure, and offline WordPress archive caching.
- **Per-site isolation without permission friction (ADR-004):** each site gets a dedicated container UID (`20001..59999`) + POSIX default ACLs so host editors can edit PHP-created files while site A cannot read/write site B.
- **Built-in observability:** realtime Log Viewer (per-site Nginx/PHP/WP logs + Docker service logs), Activity & Job recovery (`Retry`, `Resume`, `Rollback`), and a **multi-tab xterm.js Terminal / WP-CLI drawer** executing strictly inside site containers under the site UID.
- **Local-first security (ADR-013):** panel bound strictly to `127.0.0.1`, Host allowlist (anti-DNS-rebinding), Origin/CSRF verification, signed `HttpOnly` session cookies, `0600` Unix domain socket `/api/v1`, and zero host-shell endpoints.

## Requirements

- **OS:** Linux or Windows WSL2 (AlmaLinux 9, Ubuntu 22.04/24.04, Debian, Fedora, etc.)
- **Docker:** Docker Engine (`>= 24`) + Docker Compose v2 (`docker compose version`) accessible by your user (no `sudo` required)
- **Filesystem:** POSIX ACL support (`setfacl` / `getfacl`) on your workspace filesystem (standard on ext4/xfs in Linux & WSL2)

## Quickstart

### 1. Install (`~/.local/bin/woodev`)

From a local release build:

```bash
./scripts/release.sh
WOODEV_DIST_DIR=./dist ./scripts/install.sh
```

Or build directly from source (requires Go 1.24+):

```bash
./scripts/ci-local.sh build
install -m 0755 ./bin/woodev ~/.local/bin/woodev
```

### 2. Verify host prerequisites

```bash
woodev doctor
```

### 3. Initialize workspace & start shared LEMP stack

```bash
woodev init
woodev open
```

`woodev open` prints a one-time authenticated localhost login URL (e.g. `http://127.0.0.1:7070/auth?token=...`) and launches your browser.

### 4. Create & manage websites via CLI or Web UI

```bash
# Create a WordPress or WooCommerce site
woodev site create "My Store" --kind woo

# List / inspect sites
woodev site list
woodev site info my-store

# Run WP-CLI strictly as the non-root site UID
woodev wp my-store -- option get home
woodev wp my-store -- plugin list

# Follow live logs (site or shared service)
woodev logs my-store --source php-error -f
woodev logs nginx --tail 50

# Disable (503 page, preserves files & DB), re-enable, or safely delete
woodev site disable my-store
woodev site enable my-store
woodev site delete my-store --export-db --yes

# Manage shared stack & user-level systemd autostart
woodev status
woodev restart php-8.3
woodev autostart install
```

## Development & Testing

```bash
./scripts/ci-local.sh ci                # generate templ, build CSS, golangci-lint, unit tests, reproducible build
./scripts/ci-local.sh test-integration  # Docker + Playwright integration tests (isolated woodev-test-* projects)
./scripts/ci-local.sh e2e               # Full-stack Playwright E2E suite
```

## Troubleshooting

- **Port already in use:** WooDev defaults to `8080`/`8443`/`8025` to avoid conflicting with host services. Pass `--http-port` / `--https-port` / `--mailpit-port` to `woodev init` if those ports are occupied.
- **Docker unreachable:** Start Docker Desktop / `dockerd` and re-run `woodev doctor`.
- **Site permissions out of sync:** Click **Fix Permissions** on the Site Overview tab (re-applies non-destructive ADR-004 ACLs).
