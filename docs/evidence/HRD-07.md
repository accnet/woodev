# Evidence — HRD-07 · Resource benchmark & docs

- **Task:** HRD-07 (Phase P9)
- **Date:** 2026-12-05
- **Agent:** Gemini

## Summary
- Ran `go test -v -tags=integration -run TestV1ResourceBenchmarkAndLatency ./internal/app`: PASS (`22.16s`).
- Measured real v1.0.0 shared LEMP numbers:
  - Idle 5-container stack RAM: **131.76 MiB** (`mariadb` 95.51 MiB, `php-8.3` 13.71 MiB, `nginx` 9.61 MiB, `mailpit` 8.23 MiB, `redis` 4.71 MiB).
  - 5 active sites on shared stack RAM: **139.36 MiB** (+7.60 MiB delta!).
  - Full stack init: **6.93s** · WP site creation: **4.23s** · Warm WP HTTP latency (`n=20`): **p50 = 66.82 ms**, **p95 = 87.13 ms**.
- Published full benchmark report in `docs/testing/benchmarks.md`.
