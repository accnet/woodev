# Evidence — FND-01 (Repo Skeleton & Build Pipeline)

- **Task:** FND-01 · Repo skeleton & build pipeline
- **Agent:** Gemini
- **Ngày:** 2026-12-05

## Sản phẩm đã tạo

- [go.mod](../../go.mod) (`github.com/accnet/woodev`, Go 1.27.4, `templ v0.3.1118`, `cobra v1.10.2`)
- [cmd/woodev/main.go](../../cmd/woodev/main.go): binary đơn `bin/woodev`, lệnh `woodev version` in `version`, `commit`, `go`, `assets=<sha256>`.
- Toàn bộ 25 package trong `internal/` theo `docs/planning/plan.md` §4.1 + [internal/arch_test.go](../../internal/arch_test.go) (`TestModuleBoundaries`, `TestNoDirectRemoveAllOutsideFSUtil`).
- [web/embed.go](../../web/embed.go), [web/css/input.css](../../web/css/input.css), vendored `htmx.min.js` (2.0.4), `xterm.min.js` + `xterm.css` + `xterm-addon-fit.min.js` (5.5.0), `lucide-sprite.svg` (48 symbols, 14.4 KB).
- [.golangci.yml](../../.golangci.yml) (v2, bật `depguard`, `bodyclose`, `errorlint`).
- [Makefile](../../Makefile) và [scripts/ci-local.sh](../../scripts/ci-local.sh).

## Lệnh đã chạy & kết quả

```text
$ ./scripts/ci-local.sh ci
=== [1/4] Codegen & CSS ===
templ generate -> Complete (2ms)
tailwindcss v4.3.5 -> Done in 47ms
=== [2/4] Lint (golangci-lint + depguard) ===
0 issues.
=== [3/4] Unit & Import-Graph Tests ===
ok  github.com/accnet/woodev/internal  0.137s
=== [4/4] Reproducible Build Check ===
  Build 1: woodev 85de80f (... assets=8234d19eb827)
  Build 2: woodev 85de80f (... assets=8234d19eb827)
[OK] Local CI passed (assets=8234d19eb827).
```

Kiểm thử âm tính (thử thêm `import _ "github.com/accnet/woodev/internal/docker"` trong `internal/web`):
- `golangci-lint`: `import 'github.com/accnet/woodev/internal/docker' is not allowed from list 'web-and-api-boundary' (depguard)` — **BẮT ĐƯỢC**.
- `go test ./internal`: `boundary violation: internal/web imports internal/docker` — **BẮT ĐƯỢC**.

## Chưa kiểm chứng / Môi trường host

- Máy dev AlmaLinux 9.8 chưa cài `make` và `gcc` nên chưa chạy `go test -race` trực tiếp trên host (đã chạy `CGO_ENABLED=0 go test ./...` và cung cấp `scripts/ci-local.sh` làm runner không cần `make`; ghi `sudo dnf install -y make gcc` vào `progress.md` → **Needs human**).
