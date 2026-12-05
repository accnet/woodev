# WooDev — Local WordPress & WooCommerce Shared LEMP Development Panel

WooDev is a **single-binary, zero-sudo** local WordPress & WooCommerce development panel for Linux and WSL2.
It runs a **shared LEMP stack** (`nginx`, `php-fpm`, `mariadb`, `valkey`, `mailpit`) managed by Docker Compose, with **per-site non-root UID isolation + POSIX default ACLs** so both PHP-FPM and your host IDE can edit files seamlessly without `chmod 777` or root shells.

## Key Features (`v1.0.0`)

- **Single static Go binary** (`CGO_ENABLED=0`) with embedded Web UI (`templ`, HTMX, Tailwind CSS v4, xterm.js, Lucide icons) and pure-Go SQLite state (`modernc.org/sqlite`).
- **Multi-PHP runtimes & per-site switching:** install multiple PHP-FPM versions (`8.2`, `8.3`, `8.4`), configure runtime-level extensions/OPcache/PM defaults and per-site `memory_limit`/`pm`/`slowlog`, and switch any site between PHP versions with atomic validation and rollback.
- **Zero-config `.localhost` domains & Local HTTPS:** default ports `8080` / `8443` run cleanly alongside host Nginx/MariaDB (`80`/`3306`), plus optional `.test` hosts helper (`woodev hosts`), pure-Go ECDSA P-256 Local Root CA & per-site SAN TLS certificates, one-click HTTPS toggle (`FORCE_SSL_ADMIN` + URL migration), and zero-sudo trust helpers for Linux, WSL2/Windows, and Firefox.
- **One-click WordPress, WooCommerce & Blank PHP provisioning:** offline WordPress archive caching, Blank PHP mode with optional DB skip, site clone & edit (with pre-domain backup and URL search-replace), and WP recovery tools (reversible disable-all-plugins, switch to default theme, reset admin password, flush cache/rewrites, and Composer).
- **Per-site isolation without permission friction (ADR-004):** each site receives a dedicated container UID (`20001..59999`) + POSIX default ACLs so host editors can edit PHP-created files while site A cannot access site B.
- **Shared Database & Isolated Object Cache:** streaming SQL export/import (safe rollback on corrupt dumps), DB reset, connection info, optional `127.0.0.1` MariaDB port publish, on-demand idle-auto-stop Adminer, and Valkey/Redis per-site ACLs + dedicated DB indexes (`FLUSHDB` never clears other sites).
- **Backup, Restore & Retention:** verified `.woodev.tar.gz` archives (`manifest.json` + SHA-256 + `db.sql.gz` + `files/`), automatic exclusion of external mounts, restore to existing site (with safety backup) or new site, and retention enforcement.
- **External Repo Mounts & On-Demand Xdebug:** share host plugin/theme/custom repositories across multiple sites (`ro` or reversible ACL `rw`) safely without corrupting stack health when a host repo disappears; toggle Xdebug per site using a dedicated `-debug` profile (zero overhead on normal sites) with generated VS Code `launch.json` snippets.
- **Built-in Observability & Hardening:** realtime Log Viewer (site + service logs), multi-tab non-root xterm.js Terminal & WP-CLI drawer, Activity & Job Recovery (`Retry`/`Resume`/`Rollback`), live CPU/RAM service monitoring, drift detection & one-click repair, crash-loop recovery alerts, safe port migration, opt-in LAN access (`0.0.0.0` for sites only), and secret-redacted Diagnostics Bundles.
- **Local-first security (ADR-013):** panel bound strictly to `127.0.0.1`, Host allowlist (anti-DNS-rebinding), Origin/CSRF verification, signed `HttpOnly` session cookies, `0600` Unix domain socket `/api/v1`, and zero host-shell endpoints.

## Performance & Resource Footprint (`v1.0.0`)

Measured on WSL2 AlmaLinux 9.8 / Docker 29.9.1 (full methodology in [docs/testing/benchmarks.md](docs/testing/benchmarks.md)):

| Metric | Measured Result |
|---|---|
| Shared 5-container stack idle RAM (`nginx`, `php-8.3`, `mariadb`, `valkey`, `mailpit`) | **131.76 MiB** |
| Shared stack RAM with **5 active sites** | **139.36 MiB** (**+7.60 MiB** total delta) |
| Stack cold init (`woodev init`) | **6.93 s** |
| WordPress site creation (cached archive) | **4.23 s** |
| Warm WordPress HTTP response (`n=20`) | **p50 = 66.82 ms**, **p95 = 87.13 ms** |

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

### 4. CLI Reference

```bash
# Site lifecycle
woodev site create "My Store" --kind woo
woodev site create "Scratch App" --kind blank --skip-db
woodev site list
woodev site info my-store
woodev site clone my-store --name "My Store Staging"
woodev site disable my-store
woodev site enable my-store
woodev site delete my-store --export-db --yes

# Multi-PHP management & per-site PHP execution
woodev php list
woodev php install 8.4
woodev php set my-store 8.4
woodev php my-store -- -v
woodev php remove 8.2

# Non-root WP-CLI & Composer (runs strictly as site UID inside the site runtime)
woodev wp my-store -- option get home
woodev wp my-store -- plugin list
woodev composer my-store -- --version

# Backups & restore
woodev backup create my-store --kind full
woodev backup list --site my-store
woodev backup verify <backup-id>
woodev backup restore <backup-id> --new-name "Restored Store"
woodev backup delete <backup-id> --yes

# Realtime logs (site or shared service)
woodev logs my-store --source php-error -f
woodev logs nginx --tail 50

# Stack status, service restart, hosts helper & user-level autostart
woodev status
woodev restart php-8.3
woodev hosts print
woodev autostart install
```

## Development & Testing

```bash
./scripts/ci-local.sh ci                # generate templ, build CSS, golangci-lint, unit tests, reproducible build
./scripts/ci-local.sh test-integration  # Docker + Playwright integration tests (isolated woodev-test-* projects)
./scripts/ci-local.sh e2e               # Full-stack Playwright E2E suite
```

## Troubleshooting

- **Port already in use:** WooDev defaults to `8080`/`8443`/`8025` to avoid conflicting with host services. Pass `--http-port` / `--https-port` / `--mailpit-port` to `woodev init`, or migrate ports later via **Settings → Port Migration** (automatically backs up all site DBs, rewrites URLs, and recreates Nginx).
- **Docker unreachable:** Start Docker Desktop / `dockerd` and re-run `woodev doctor`.
- **Config drift or crashed service:** Open **Services** to inspect detected drift (one-click **Repair**) or crash-loop recovery guidance with recent error logs.
- **Site permissions out of sync:** Click **Fix Permissions** on the Site Overview tab (re-applies non-destructive ADR-004 ACLs).
- **Need support diagnostics:** Export a redacted `.tar.gz` bundle from **Settings → Diagnostics Bundle** (automatically scrubs passwords, tokens, and session secrets).
