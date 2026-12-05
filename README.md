# WooDev — Local WordPress & WooCommerce Shared LEMP Development Panel

> 🇻🇳 Xem hướng dẫn sử dụng đầy đủ bằng tiếng Việt tại [docs/USER_GUIDE.vi.md](docs/USER_GUIDE.vi.md).

WooDev is a **single-binary, zero-sudo** local WordPress & WooCommerce development panel for Linux and WSL2.
It runs a **shared LEMP stack** (`nginx`, `php-fpm`, `mariadb`, `valkey`, `mailpit`, on-demand `adminer`) managed by Docker Compose, with **per-site non-root UID isolation + POSIX default ACLs** so both PHP-FPM and your host IDE can edit files seamlessly without `chmod 777` or root shells.

---

## Table of Contents

- [Key Features](#key-features-v100)
- [Performance & Resource Footprint](#performance--resource-footprint-v100)
- [Requirements](#requirements)
- [Installation](#installation)
- [Quickstart](#quickstart)
- [Workspace Layout](#workspace-layout)
- [User Guides](#user-guides)
  - [Creating Sites (WordPress, WooCommerce, Blank PHP)](#1-creating-sites-wordpress-woocommerce-blank-php)
  - [Multi-PHP & Pool Settings](#2-multi-php--pool-settings)
  - [Database, Adminer & Isolated Redis Object Cache](#3-database-adminer--isolated-redis-object-cache)
  - [Backup, Restore & Clone](#4-backup-restore--clone)
  - [External Plugin/Theme Repo Mounts](#5-external-plugintheme-repo-mounts)
  - [Local HTTPS & Trusting the Local Root CA](#6-local-https--trusting-the-local-root-ca)
  - [On-Demand Xdebug & VS Code Setup](#7-on-demand-xdebug--vs-code-setup)
  - [Autostart, `.test` Domains & LAN Access](#8-autostart-test-domains--lan-access)
- [CLI Reference](#cli-reference)
- [Upgrading & Uninstalling](#upgrading--uninstalling)
- [Development & Testing](#development--testing)
- [Troubleshooting](#troubleshooting)

---

## Key Features (`v1.0.0`)

- **Single static Go binary** (`CGO_ENABLED=0`) with embedded Web UI (`templ`, HTMX, Tailwind CSS v4, xterm.js, Lucide icons) and pure-Go SQLite state (`modernc.org/sqlite`).
- **Multi-PHP runtimes & per-site switching:** install multiple PHP-FPM versions (`8.1`, `8.2`, `8.3`, `8.4`), configure runtime-level extensions/OPcache/PM defaults and per-site `memory_limit`/`pm`/`slowlog`, and switch any site between PHP versions with atomic validation and rollback.
- **Zero-config `.localhost` domains & Local HTTPS:** default ports `8080` / `8443` run cleanly alongside host Nginx/MariaDB (`80`/`3306`), plus optional `.test` hosts helper (`woodev hosts`), pure-Go ECDSA P-256 Local Root CA & per-site SAN TLS certificates, one-click HTTPS toggle (`FORCE_SSL_ADMIN` + URL migration), and zero-sudo trust helpers for Linux, WSL2/Windows, and Firefox.
- **One-click WordPress, WooCommerce & Blank PHP provisioning:** offline WordPress archive caching, Blank PHP mode with optional DB skip, site clone & edit (with pre-domain backup and URL search-replace), and WP recovery tools (reversible disable-all-plugins, switch to default theme, reset admin password, flush cache/rewrites, and Composer).
- **Per-site isolation without permission friction (ADR-004):** each site receives a dedicated container UID (`20001..59999`) + POSIX default ACLs so host editors can edit PHP-created files while site A cannot access site B.
- **Shared Database & Isolated Object Cache:** streaming SQL export/import (safe rollback on corrupt dumps), DB reset, connection info, optional `127.0.0.1` MariaDB port publish, on-demand idle-auto-stop Adminer, and Valkey/Redis per-site ACLs + dedicated DB indexes (`FLUSHDB` never clears other sites).
- **Backup, Restore & Retention:** verified `.woodev.tar.gz` archives (`manifest.json` + SHA-256 + `db.sql.gz` + `files/`), automatic exclusion of external mounts, restore to existing site (with safety backup) or new site, and retention enforcement.
- **External Repo Mounts & On-Demand Xdebug:** share host plugin/theme/custom repositories across multiple sites (`ro` or reversible ACL `rw`) safely without corrupting stack health when a host repo disappears; toggle Xdebug per site using a dedicated `-debug` profile (zero overhead on normal sites) with generated VS Code `launch.json` snippets.
- **Built-in Observability & Hardening:** realtime Log Viewer (site + service logs), multi-tab non-root xterm.js Terminal & WP-CLI drawer, Activity & Job Recovery (`Retry`/`Resume`/`Rollback`), live CPU/RAM service monitoring, drift detection & one-click repair, crash-loop recovery alerts, safe port migration, opt-in LAN access (`0.0.0.0` for sites only), and secret-redacted Diagnostics Bundles.
- **Local-first security (ADR-013):** panel bound strictly to `127.0.0.1`, Host allowlist (anti-DNS-rebinding), Origin/CSRF verification, signed `HttpOnly` session cookies, `0600` Unix domain socket `/api/v1`, and zero host-shell endpoints.

---

## Performance & Resource Footprint (`v1.0.0`)

Measured on WSL2 AlmaLinux 9.8 / Docker 29.9.1 (full methodology in [docs/testing/benchmarks.md](docs/testing/benchmarks.md)):

| Metric | Measured Result |
|---|---|
| Shared 5-container stack idle RAM (`nginx`, `php-8.3`, `mariadb`, `valkey`, `mailpit`) | **131.76 MiB** |
| Shared stack RAM with **5 active sites** | **139.36 MiB** (**+7.60 MiB** total delta) |
| Stack cold init (`woodev init`) | **6.93 s** |
| WordPress site creation (cached archive) | **4.23 s** |
| Warm WordPress HTTP response (`n=20`) | **p50 = 66.82 ms**, **p95 = 87.13 ms** |

---

## Requirements

- **OS:** Linux or Windows WSL2 (AlmaLinux 9, Ubuntu 22.04/24.04, Debian, Fedora, Arch, etc.)
- **Docker:** Docker Engine (`>= 24`) + Docker Compose v2 (`docker compose version`) accessible by your user (add your user to the `docker` group — **no `sudo` required** to run WooDev)
- **Filesystem:** Native Linux filesystem (`ext4`, `xfs`, `btrfs`) with POSIX ACL support (`setfacl` / `getfacl`). On WSL2, always keep the workspace inside Linux home (e.g. `~/WooDev`), **not** `/mnt/c`.

---

## Installation

### Option 1 — Quick Install from GitHub Release (Recommended, Zero-Sudo)

Installs the verified static binary into `~/.local/bin/woodev` (supports `linux/amd64` and `linux/arm64`):

```bash
curl -fsSL https://raw.githubusercontent.com/accnet/woodev/v1.0.0/scripts/install.sh | bash
```

Ensure `~/.local/bin` is in your `PATH`:

```bash
export PATH="$HOME/.local/bin:$PATH"
```

### Option 2 — Manual Download from Releases

Download the binary and `SHA256SUMS` from [GitHub Releases](https://github.com/accnet/woodev/releases/tag/v1.0.0):

```bash
# Example for linux/amd64
curl -fsSLO https://github.com/accnet/woodev/releases/download/v1.0.0/woodev-v1.0.0-linux-amd64
curl -fsSLO https://github.com/accnet/woodev/releases/download/v1.0.0/SHA256SUMS
grep " woodev-v1.0.0-linux-amd64$" SHA256SUMS | sha256sum -c -
install -Dm0755 woodev-v1.0.0-linux-amd64 ~/.local/bin/woodev
```

### Option 3 — Build from Source

Requires Go 1.24+, `templ`, and Tailwind CSS v4 standalone CLI (installable via `./scripts/dev-setup.sh`):

```bash
git clone https://github.com/accnet/woodev.git
cd woodev
./scripts/ci-local.sh build
install -Dm0755 ./bin/woodev ~/.local/bin/woodev
```

---

## Quickstart

### 1. Check host prerequisites

```bash
woodev doctor
```

Verifies Docker Engine, Compose v2, workspace filesystem + POSIX default ACLs, free disk space, port availability, SELinux status, and user-level `systemd`.

### 2. Initialize workspace & start the shared LEMP stack

```bash
woodev init
```

- Creates `~/WooDev` (override with `--workspace /path/to/dir` or `WOODEV_WORKSPACE`).
- Builds the default `woodev/php-8.3` image once (cached locally) and starts `nginx`, `php-8.3`, `mariadb`, `valkey`, and `mailpit`.
- Default ports: **HTTP `8080`**, **HTTPS `8443`**, **Mailpit `8025`**, **Panel `7070`** (override via `--http-port`, `--https-port`, `--mailpit-port`).

### 3. Open the Web Panel

```bash
woodev open
```

`woodev open` starts the daemon if needed, prints a one-time authenticated localhost login URL (e.g. `http://127.0.0.1:7070/auth?token=...`), and launches your browser. Use `woodev open --no-browser` to only print the URL.

> **Tip:** You can also run the entire initial setup visually through the **Onboarding Wizard** by opening `woodev open` before calling `woodev init`.

---

## Workspace Layout

```text
~/WooDev/
├── sites/
│   └── <slug>/
│       ├── public/             # Document root (edit directly from your host IDE)
│       ├── logs/               # nginx-access.log, nginx-error.log, php-error.log, php-slow.log
│       ├── conf/
│       │   ├── nginx/          # Generated vhost + preserved custom.conf
│       │   └── php/            # Generated pool + preserved custom.ini
│       └── site.yaml           # Site manifest
├── stack/                      # Generated docker-compose.yml, runtime configs, Valkey ACLs
├── backups/                    # Verified .woodev.tar.gz archives & pre-delete SQL dumps
├── cache/                      # Offline WordPress & WooCommerce archive cache
└── state/                      # woodev.db (SQLite), secrets, Local Root CA (0600), daemon logs
```

---

## User Guides

### 1. Creating Sites (WordPress, WooCommerce, Blank PHP)

- **Web UI:** Go to **Websites → New Website**, choose **WordPress**, **WooCommerce** (auto-installs WooCommerce, creates shop pages, skips onboarding wizard), or **Blank PHP** (optional skip-DB mode), then submit.
- **CLI:**
  ```bash
  woodev site create "My Shop" --kind woo
  woodev site create "My Blog" --kind wordpress
  woodev site create "Plain App" --kind blank --skip-db
  ```
- Open your site at `http://<slug>.localhost:8080` (zero `/etc/hosts` configuration required).
- Edit files directly inside `~/WooDev/sites/<slug>/public/` using VS Code / PhpStorm — POSIX default ACLs keep permissions synced between your host user and the site's isolated PHP-FPM UID.

### 2. Multi-PHP & Pool Settings

- **Install additional PHP versions:** Open **Runtimes** in the Web UI or run:
  ```bash
  woodev php install 8.4
  woodev php set my-shop 8.4
  ```
- **Runtime-level settings** (`/runtimes`): OPcache enable/memory, PM defaults, and PHP extension toggles (shows an impact list of all sites using that runtime before applying).
- **Site-level settings** (Site → **PHP** tab): `memory_limit`, `upload_max_filesize`, `max_execution_time`, `pm` (`ondemand`/`dynamic`), `pm.max_children`, and `php-slow.log` threshold.
- **Custom INI / Nginx rules:** Add custom directives to `sites/<slug>/conf/php/custom.ini` or `sites/<slug>/conf/nginx/custom.conf` — WooDev validates them with `php-fpm -t` / `nginx -t` and automatically rolls back if invalid.

### 3. Database, Adminer & Isolated Redis Object Cache

Open any site → **Database** tab:
- **Adminer (on-demand):** Click **Open Adminer** — starts a localhost-only Adminer container prefilled with server/user/database (password is never placed in URLs) and auto-stops after idle timeout.
- **Safe SQL Import & Export:** Stream `.sql.gz` exports without memory spikes; imports automatically create a pre-import backup, stage in a temporary DB, and roll back cleanly if the SQL file is corrupt (optional domain search-replace included).
- **Publish MariaDB Port (opt-in):** Bind MariaDB to `127.0.0.1:<port>` for external tools like TablePlus, DBeaver, or DataGrip.
- **Isolated Redis Object Cache (Valkey 8):** Toggle **Object Cache** per site — each site receives its own Valkey ACL user and dedicated DB index, so **Clear Cache** (`FLUSHDB`) or `wp cache flush` never affects other sites.

### 4. Backup, Restore & Clone

- **Create & verify backups:** Go to **Backups** or run:
  ```bash
  woodev backup create my-shop --kind full   # full | db | files
  woodev backup verify <backup-id>
  ```
- **Restore:** Restore into the **existing site** (creates an automatic safety backup first) or into a **brand-new site** (automatically performs domain search-replace and fixes permissions).
- **Clone site:** Duplicate any site (new slug, domain, UID, and DB; external mounts are re-linked without copying):
  ```bash
  woodev site clone my-shop --name "My Shop Staging"
  ```

### 5. External Plugin/Theme Repo Mounts

Develop a shared plugin or theme Git repository across multiple WordPress sites without copying files:
1. Open Site → **Mounts** tab → **Attach Mount**.
2. Choose host directory (e.g. `~/repos/my-woo-plugin`), kind (`plugin`, `theme`, or `custom`), target path inside `wp-content`, and mode (`ro` or `rw` with reversible POSIX ACLs).
3. You can attach the same host repo to multiple sites simultaneously.
4. External repos are **never deleted** when detaching a mount or deleting a site, and are **excluded from backups** (only referenced in `manifest.json`).

### 6. Local HTTPS & Trusting the Local Root CA

1. Open Site → **Overview** (or **HTTPS** settings) and toggle **HTTPS** on (optionally enable HTTP → HTTPS `301` redirect and `FORCE_SSL_ADMIN`).
2. Download the Local Root CA certificate from **Settings → Local CA** (or `GET /tls/root-ca.crt`) and install it once:
   - **Debian / Ubuntu:**
     ```bash
     sudo cp ~/WooDev/state/ca/rootCA.crt /usr/local/share/ca-certificates/woodev-local-ca.crt
     sudo update-ca-certificates
     ```
   - **AlmaLinux / RHEL / Fedora:**
     ```bash
     sudo cp ~/WooDev/state/ca/rootCA.crt /etc/pki/ca-trust/source/anchors/woodev-local-ca.crt
     sudo update-ca-trust
     ```
   - **Windows (for WSL2 browsers — Chrome / Edge):** Run in PowerShell:
     ```powershell
     certutil.exe -user -addstore Root "\\wsl.localhost\<Distro>\home\<user>\WooDev\state\ca\rootCA.crt"
     ```
   - **Firefox:** Settings → Privacy & Security → Certificates → View Certificates → Authorities → Import `rootCA.crt` (or enable `security.enterprise_roots.enabled` in `about:config`).

### 7. On-Demand Xdebug & VS Code Setup

WooDev keeps Xdebug disabled in standard PHP runtimes so normal browsing runs at full speed (ADR-011).
1. Open Site → **PHP** tab and toggle **Xdebug** on — WooDev moves only that site to a dedicated `-debug` FPM profile (reuses the same image, zero rebuild).
2. Copy the generated VS Code `.vscode/launch.json` snippet directly from the Xdebug card (includes the correct `pathMappings` and WSL2/Linux `client_host`).
3. Start listening on port `9003` in VS Code and refresh your site.

### 8. Autostart, `.test` Domains & LAN Access

- **Autostart on login/boot (`systemd --user`, zero-sudo):**
  ```bash
  woodev autostart install
  woodev autostart status
  ```
- **Optional `.test` domains:** Print or apply managed `# woodev begin/end` hosts entries via:
  ```bash
  woodev hosts print
  ```
- **Opt-in LAN Access:** Enable in **Settings → Network** to bind Nginx HTTP/HTTPS ports on `0.0.0.0` (for testing on phones/tablets on your LAN). The WooDev control panel itself **always remains bound strictly to `127.0.0.1`**.

---

## CLI Reference

```bash
# Diagnostics, init & panel
woodev doctor [--json]
woodev init [--http-port 8080] [--https-port 8443] [--mailpit-port 8025]
woodev open [--no-browser]
woodev serve [--port 7070] [--dev]
woodev status [--json]
woodev version [--daemon]

# Stack & service control
woodev start [service]
woodev stop [service]
woodev restart [service]
woodev autostart install|uninstall|status
woodev hosts print

# Site lifecycle
woodev site list
woodev site info <slug>
woodev site create "<Name>" --kind wordpress|woo|blank [--php 8.3] [--skip-db]
woodev site clone <slug> --name "<New Name>"
woodev site enable <slug>
woodev site disable <slug>
woodev site delete <slug> [--export-db] --yes

# Multi-PHP & non-root execution (runs strictly as site UID inside container)
woodev php list
woodev php install <8.1|8.2|8.3|8.4>
woodev php remove <version>
woodev php default <version>
woodev php set <slug> <version>
woodev php <slug> -- <php-args...>
woodev wp <slug> -- <wp-cli-args...>
woodev composer <slug> -- <composer-args...>

# Backups
woodev backup list [--site <slug>]
woodev backup create <slug> [--kind full|db|files]
woodev backup verify <backup-id>
woodev backup restore <backup-id> [--new-name "<Name>"] [--yes]
woodev backup delete <backup-id> --yes

# Realtime logs (site or shared service)
woodev logs <slug|service> [--source php-error|php-slow|nginx-error|nginx-access|wp-debug] [-f] [--tail 100]
```

---

## Upgrading & Uninstalling

### Upgrade to a newer release

Re-run the installer — WooDev automatically backs up `state/woodev.db` (`woodev.db.bak-*`) before applying forward SQLite schema migrations:

```bash
curl -fsSL https://raw.githubusercontent.com/accnet/woodev/v1.0.0/scripts/install.sh | bash
```

### Uninstall

```bash
woodev stop
woodev autostart uninstall
rm -f ~/.local/bin/woodev
# Optional: remove Docker containers/volumes labeled dev.woodev.managed=true and ~/WooDev workspace
```

---

## Development & Testing

```bash
./scripts/ci-local.sh ci                # generate templ, build CSS, golangci-lint, unit tests, reproducible build
./scripts/ci-local.sh test-integration  # Docker + Playwright integration tests (isolated woodev-test-* projects)
./scripts/ci-local.sh e2e               # Full-stack Playwright E2E suite
./scripts/release.sh                    # Build static linux/amd64 + linux/arm64 binaries + SHA256SUMS
```

---

## Troubleshooting

- **Port already in use (`80`/`3306` vs `8080`/`8443`):** WooDev defaults to `8080`/`8443`/`8025` so existing host Nginx/MariaDB instances remain untouched. You can change ports later via **Settings → Port Migration** (automatically backs up all site DBs, rewrites URLs, and recreates Nginx).
- **Docker unreachable:** Ensure `dockerd` / Docker Desktop is running and your user is in the `docker` group (`groups`), then re-run `woodev doctor`.
- **SELinux on bare-metal Fedora/AlmaLinux/RHEL:** Run `woodev doctor` to inspect SELinux mode; if `Enforcing` blocks container mounts, apply container file contexts (`chcon -Rt svirt_sandbox_file_t ~/WooDev/sites`) or configure SELinux policy accordingly.
- **Config drift or crashed service:** Open **Services** to view detected config drift (one-click **Repair**) or crash-loop recovery guidance with recent container logs.
- **Site permissions out of sync:** Click **Fix Permissions** on the Site Overview tab (non-destructively re-applies ADR-004 POSIX ACLs).
- **WordPress plugin broke the site (White Screen of Death):** Open Site → **Overview → WP Recovery Tools** to reversibly disable all plugins, switch to the default theme, or reset the WP admin password.
- **Support diagnostics:** Download a redacted `.tar.gz` bundle from **Settings → Diagnostics Bundle** (automatically scrubs passwords, tokens, and session secrets).
