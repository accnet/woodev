# Evidence — WEB-01: Nginx vhost renderer

- **Date:** 2026-12-05
- **Agent:** Gemini
- **Branch:** `feat/WEB-01-nginx-vhost`
- **Environment:** AlmaLinux 9.8 (WSL2), Go 1.27.4, Docker Engine 29.9.1, `nginx:1.27-alpine`, golangci-lint v2.15.0

## Deliverables

- `internal/webserver/vhost.go`: `VhostSpec`, `RenderVhost` supporting active HTTP, active HTTPS (HTTP/2 + Local CA cert paths), and disabled 503 HTML page (without FPM references), dual-stack `listen` + `[::]`, WP `try_files`, PHP-FPM Unix socket upstream with `HTTP_HOST $http_host`, hidden-file/`.git`/`wp-config.php` deny rules, per-site logs in `/srv/sites/<slug>/logs/`, and `include /srv/sites/<slug>/conf/nginx/custom.conf`.
- `internal/fsutil/acl.go` & `internal/stack/render.go`: mounted `/srv/sites` rw on nginx while granting nginx UID `101` write ACL strictly inside `sites/<slug>/logs` (`public/` stays strictly `r-x` read-only for nginx).
- `internal/webserver/testdata/`: 3 golden configs (`active_http`, `active_https`, `disabled_site`).
- `internal/webserver/{vhost_test.go,vhost_integration_test.go}`: golden tests + real `nginx -t` inside `nginx:1.27-alpine`.

## Commands & Results

### 1. Local CI
```bash
./scripts/ci-local.sh ci
```
Result: `golangci-lint` **0 issues**, all unit tests **PASS**, reproducible build **PASS**.

### 2. Real `nginx -t` Container Validation
```bash
./scripts/ci-local.sh test-integration ./internal/webserver
```
Result:
```text
=== RUN   TestRenderedVhostsPassNginxConfigTestInContainer
    vhost_integration_test.go:68: nginx -t: nginx: the configuration file /etc/nginx/nginx.conf syntax is ok
        nginx: configuration file /etc/nginx/nginx.conf test is successful
--- PASS: TestRenderedVhostsPassNginxConfigTestInContainer (0.46s)
PASS
```

## Unverified / Notes

- `go test -race` pending host `gcc` installation.
