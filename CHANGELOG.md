# Changelog

All notable changes to WooDev are documented in this file.

## [v1.0.0] — 2026-12-05 (General Availability)

### Highlights
- **Multi-PHP Runtimes & Pool Tuning (P5):**
  - Install and remove multiple PHP-FPM runtimes (`8.2`, `8.3`, `8.4`) with shared-runtime impact analysis.
  - Atomic per-site PHP version switching (pool create → vhost upstream swap → probe → old pool removal, with automatic rollback).
  - Runtime-level settings (extensions, OPcache, PM defaults), site-level PHP overrides (`memory_limit`, upload limits, `pm`, `max_children`), pool slowlogs, `/runtimes` & Site PHP UI, and `woodev php list|install|remove|set|<slug> -- <args>`.
- **Database Tools, Isolated Redis Object Cache & WP Recovery (P6):**
  - Streaming SQL export (`.sql.gz`), safe SQL import (automatic pre-import backup + rollback on corrupt dumps + optional domain search-replace), DB reset, size/connection info, optional `127.0.0.1` MariaDB publish port, and on-demand idle-auto-stop Adminer.
  - Per-site Valkey/Redis ACLs (`ACL LOAD` without restart) and dedicated DB indexes; one-click Redis Object Cache enable/disable, isolated `FLUSHDB` cache clearing, and memory/key stats.
  - WordPress recovery tools (reversible disable-all-plugins, switch to default theme, reset admin password, full cache/rewrite flush) and non-root `woodev composer <slug> -- <args>`.
- **Backup, Restore, Clone, Edit & Blank PHP (P7):**
  - Verified `.woodev.tar.gz` backup format (`manifest.json` + SHA-256 + `db.sql.gz` + `files/`) with TarSlip/symlink-escape checks, cancel-safe atomic creation, external mount exclusion, retention pruning, restore to existing (with safety backup) or new site, `/backups` UI, and `woodev backup` CLI.
  - One-click Site Clone, Site Edit (display name, domain with pre-domain backup + search-replace, `WP_ENVIRONMENT_TYPE`), and Blank PHP sites with optional DB skip.
- **External Repo Mounts, Local HTTPS, Xdebug & Power Settings (P8):**
  - External host repository mounts (`plugin`/`theme`/`custom`, `ro` or reversible ACL `rw`) shared across multiple sites with safe missing-source isolation.
  - Pure-Go ECDSA P-256 Local Root CA & per-site SAN TLS certificates (`state/ca` `0600`), per-site HTTPS toggle with optional 301 redirect & `FORCE_SSL_ADMIN`, and zero-sudo trust helpers for Linux, WSL2/Windows, and Firefox.
  - ADR-011 on-demand Xdebug (`-debug` profile reusing base image, zero overhead on non-debug sites, VS Code `launch.json` helper).
  - Opt-in LAN access (`0.0.0.0` for Nginx web ports while panel stays strictly `127.0.0.1`), full Settings (default IDE, default site kind/WP_DEBUG, backup retention), and secret-redacted Diagnostics Bundle export.
- **Hardening, Benchmarks & v0.1 → v1.0 Upgrade Verification (P9):**
  - Config drift detection & one-click Repair, service crash-loop recovery alerts, live per-container CPU/RAM stats (parallelized sampling), and full HTTP/HTTPS port migration workflow.
  - Automated full mandatory scenario verification (all 17 scenarios covered), comprehensive Light/Dark Playwright UX pass across all screens, published real-stack benchmarks (`131.76 MiB` idle, `139.36 MiB` at 5 sites), and verified v0.1 → v1.0 SQLite forward migration with pre-migration backup.

## [v0.1.0] — 2026-12-05 (MVP Release)

### Highlights
- **Foundation & Architecture (P0–P1):**
  - Single-binary Go daemon & CLI (`CGO_ENABLED=0`) with embedded `templ`, HTMX, Tailwind CSS v4, xterm.js, and Lucide sprite assets.
  - Pure-Go SQLite (`modernc.org/sqlite`) with WAL mode, migrations, and structured audit/app logging (`slog`).
  - Durable Job Engine with canonical lock ordering (`stack → runtime → site`), step-level `Do`/`Undo`, crash recovery (`RecoverOnStartup`), and `Retry`/`Resume`/`Rollback` actions.
  - ADR-013 panel security middleware (127.0.0.1 bind, DNS-rebinding Host allowlist, Origin/CSRF protection, signed `HttpOnly` session cookies, `0600` Unix socket `/api/v1`).
- **Onboarding & Shared LEMP Stack (P2):**
  - Host preflight diagnostics (`woodev doctor` + `/onboarding` wizard) checking Docker, Compose, POSIX ACLs, disk space, ports, SELinux, and systemd.
  - Managed shared stack (`nginx`, `php-8.3`, `mariadb`, `valkey`, `mailpit`) with strict `dev.woodev.managed=true` label isolation, atomic compose validation, live Docker event watcher, Services UI with impact analysis, Settings MVP, and user-level `systemd` autostart (`woodev autostart`).
- **Site Lifecycle MVP (P3):**
  - WordPress, WooCommerce (auto-activated with shop pages & skipped onboarding wizard), and Blank PHP site creation with offline WP core archive caching.
  - ADR-004 per-site non-root UID (`20001..59999`) + POSIX default ACLs for seamless host IDE editing and cross-site isolation.
  - Atomic PHP-FPM pool & Nginx vhost pipelines (`php-fpm -t`, `nginx -t`) with user override preservation (`custom.conf`, `custom.ini`) and zero-downtime rollback on invalid configs.
  - Site enable/disable (503 maintenance vhost), safe deletion (non-following symlink unlink, PHP `0700` dir cleanup, pre-delete `.sql.gz` export), Mailpit mail capture, Open Folder/IDE launcher, and live status aggregation separating site errors from shared service outages.
- **Observability, Terminal & CLI (P4):**
  - Shared realtime Log Viewer (Site Logs tab, Services, Global Bottom Drawer) supporting log rotation/truncation, server-side filtering, and download.
  - Activity & Job Recovery UI (`/jobs` + Bottom Drawer).
  - Authenticated multi-tab xterm.js Terminal & WP-CLI drawer (`WS /terminal/site/{slug}`) running strictly as non-root `<uid>:<uid>` with resize, copy/paste, Light/Dark theme sync, and zero leaked processes.
  - Full CLI parity: `woodev site list|info|create|enable|disable|delete`, non-root `woodev wp <slug> -- <args>`, and `woodev logs <slug|service> [-f]`.
  - Automated 10-scenario MVP failure suite (`REL-01`), reproducible `linux/amd64` + `linux/arm64` release builds, and user-space `scripts/install.sh`.
