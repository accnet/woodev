# Changelog

All notable changes to WooDev are documented in this file.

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
