# Evidence — FND-03 (`fsutil` & `execx`)

- **Task:** FND-03 · fsutil & execx
- **Agent:** Gemini
- **Ngày:** 2026-12-05

## Sản phẩm đã tạo

- [internal/execx/execx.go](../../internal/execx/execx.go) + [execx_test.go](../../internal/execx/execx_test.go): `execx.Run(ctx, opts, name, args...)` tách biệt hoàn toàn tham số (không shell), timeout, capture stdout/stderr, ánh xạ sang `core.ErrExternal`.
- [internal/fsutil/fsutil.go](../../internal/fsutil/fsutil.go): `SafeJoin` (chặn `..`, absolute, null byte, symlink thoát root kể cả khi tệp con chưa tồn tại), `AtomicWrite` (temp cùng thư mục + `fsync` file + atomic rename + `fsync` thư mục), `SafeRemoveAll` (từ chối xóa `root`/ngoài `root`, không follow symlink, kiểm tra `st_dev` chặn vượt mount boundary). Mọi lỗi đều kèm đường dẫn tuyệt đối đã resolve.
- [internal/fsutil/acl.go](../../internal/fsutil/acl.go): `ApplySiteACL` (`setfacl -R -P` không follow symlink, cấp `host:rwX`, `siteUID:rwX`, `nginx 101:rX`, `o::---`), `GetACL`, `TestACLSupport`.
- [internal/fsutil/fsutil_test.go](../../internal/fsutil/fsutil_test.go): Table test path traversal/symlink, mount boundary (`st_dev`), crash test subprocess cho `AtomicWrite`, kiểm thử `setfacl`/`getfacl` thật trên ext4.

## Lệnh đã chạy & kết quả

- `./scripts/ci-local.sh ci`: `golangci-lint` 0 issues · `ok github.com/accnet/woodev/internal/execx` (0.116s) · `ok github.com/accnet/woodev/internal/fsutil` (0.040s) · `ok github.com/accnet/woodev/internal` (0.117s, xác nhận không có `os.RemoveAll` ngoài `fsutil`).
