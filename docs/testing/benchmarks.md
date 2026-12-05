# WooDev v1.0.0 — Resource & Latency Benchmarks (`HRD-07`)

Measured on real production WooDev `v1.0.0` shared LEMP stack (`TestV1ResourceBenchmarkAndLatency`, 2026-12-05).

## Environment
- **Host:** WSL2 AlmaLinux 9.8 (`linux/amd64`)
- **Docker Engine:** 29.9.1 · **Compose:** v5.6.0
- **Images:** `nginx:1.27-alpine`, `woodev/php-8.3`, `mariadb:11.4`, `valkey/valkey:8-alpine`, `axllent/mailpit:latest`
- **PHP-FPM Strategy:** Shared container per PHP version, per-site isolated UID pools (`pm=ondemand`, `pm.process_idle_timeout=10s`), zero Xdebug overhead in standard runtime (ADR-011).

## Measured Results (v1.0.0 vs SPK-11 Baseline)

| Metric | Idle (0 sites) | 5 Active Sites (Shared LEMP) | Delta (5 sites) |
|---|---:|---:|---:|
| `mariadb` RAM | 95.51 MiB | 102.04 MiB | +6.53 MiB |
| `php-8.3` RAM | 13.71 MiB | 13.86 MiB | +0.15 MiB |
| `nginx` RAM | 9.61 MiB | 10.76 MiB | +1.15 MiB |
| `mailpit` RAM | 8.23 MiB | 8.11 MiB | -0.12 MiB |
| `redis` (Valkey 8) RAM | 4.71 MiB | 4.58 MiB | -0.13 MiB |
| **Total Shared Stack RAM** | **131.76 MiB** | **139.36 MiB** | **+7.60 MiB** |

| Operation / Latency Metric | Measured Result |
|---|---:|
| Full 5-service stack cold init → healthy | **6.93s** |
| WordPress site creation (cached core zip, DB, pool, vhost, HTTP 200) | **4.23s** |
| Warm WordPress homepage HTTP latency (`n=20`, p50) | **66.82 ms** |
| Warm WordPress homepage HTTP latency (`n=20`, p95) | **87.13 ms** |

## Takeaway
Running 5 isolated websites on WooDev's shared LEMP architecture consumes **139.36 MiB total** — only **+7.60 MiB** above the idle stack baseline, compared to ~1.2–2.0 GiB typically required by per-site Docker Compose stacks (5× MariaDB + 5× Nginx + 5× PHP-FPM).
