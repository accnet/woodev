# Evidence — SPK-01 (Ownership & POSIX Default ACL trên Bind Mount — ADR-004)

- **Task:** SPK-01 · Ownership & ACL trên bind mount (ADR-004)
- **Agent:** Gemini
- **Ngày:** 2026-12-05
- **Môi trường:** WSL2 kernel 6.18.58.1, AlmaLinux 9.8, ext4 (`/tmp`, `/home`), Docker Engine 29.9.1, Compose v5.6.0, image `php:8.3-fpm`, host user `uid=1000(accnet)`, 2 PHP-FPM pools `site1` (`uid=20001`) và `site2` (`uid=20002`), project `woodev-test-gemini-spk01`.

## Lệnh đã chạy

```bash
./spikes/SPK-01/run.sh
```

Script dựng container `php:8.3-fpm` với 2 pool (`user=site1` UID 20001 và `user=site2` UID 20002), áp đặt ACL khởi tạo trên `sites/<slug>`:
```bash
chmod 0711 "${WS}" "${WS}/sites"
chmod 0700 "${dir}"
setfacl -R -b "${dir}"
setfacl -R -m "u:${HOST_UID}:rwX,u:${SITE_UID}:rwX,g::---,o::---,m::rwx" "${dir}"
setfacl -R -d -m "u:${HOST_UID}:rwX,u:${SITE_UID}:rwX,g::---,o::---,m::rwx" "${dir}"
```
Sau đó gọi trực tiếp FastCGI tới PHP-FPM (`fcgi_call.py`) và chạy toàn bộ ma trận kịch bản.

## Bảng kết quả Pass / Fail

| ID | Kịch bản kiểm thử | Kết quả | Chi tiết đo được |
|---|---|---|---|
| T0 | Danh tính pool FPM | **PASS** | `uid=20001 gid=20001 umask=0022` |
| T1a | Plugin PHP gọi trực tiếp `mkdir(..., 0755, true)` → host edit / create / delete | **PARTIAL** | `host edit: PASS`; `host create: FAIL`, `host delete: FAIL`. Nguyên nhân: mode `0755` đặt POSIX ACL `mask::r-x` trên thư mục mới → `user:accnet:rwx #effective:r-x`. Khắc phục tức thời bằng `fix-permissions` phía container (`chmod -R g+rwX` dưới UID site). |
| T1b | WordPress `wp_mkdir_p()` / `FS_CHMOD_DIR` (`(stat(ABSPATH) & 0777) \| 0755 = 0775`) → host edit / create / delete | **PASS** | `perms=0775`, `mask::rwx`; `host edit: PASS`, `host create: PASS`, `host delete: PASS`. |
| T2a | VS Code Remote WSL save (ghi trực tiếp) → PHP rw | **PASS** | `R:OK W:OK` |
| T2b | VS Code atomic temp+rename cùng thư mục → PHP rw | **PASS** | `R:OK W:OK` |
| T2c | `mv` file từ `/tmp` vào site (ngoài cây default ACL) → PHP rw | **FAIL (cần fix-permissions)** | `R:FAIL W:FAIL` vì file giữ nguyên inode/mode `0600` từ `/tmp` (không kế thừa default ACL). |
| T3 | `git checkout` / `git stash` trên host → PHP rw | **PASS** | `tracked.php: R:OK W:OK`, `branch-only.php: R:OK W:OK`. |
| T4 | `composer install` (tạo cây `vendor/`) trên host → PHP rw | **PASS** | `R:OK W:OK`. |
| T5 | `unzip`, `cp -a`, `rsync -a` file mode `0644` vào site → PHP rw | **PARTIAL (R:OK, W:FAIL)** | Cả 3 lệnh đặt mode `0644` → thu hẹp ACL `mask::r--`. PHP vẫn đọc/chạy được code nhưng không ghi đè cho tới khi chạy `fix-permissions`. |
| T6 | `chmod 644` làm hẹp ACL mask & kiểm thử `fix-permissions` | **XÁC NHẬN** | `chmod 644` đặt `mask::r--` (`R:OK W:FAIL`). `setfacl` từ host trên file của host **PASS**; `setfacl` từ host trên thư mục do UID 20001 sở hữu báo `EPERM (Operation not permitted)`. Chạy `chmod -R g+rwX` trong container dưới UID 20001 khôi phục `mask::rwx` → host xóa file **PASS**. |
| T7 | Cách ly giữa site1 (20001) và site2 (20002) | **PASS** | Cả qua PHP-FPM (`open_basedir`) lẫn truy cập FS trực tiếp (`docker exec -u 20001`) đều trả `DENIED` cho cả read & write. |
| T8 | Xóa toàn bộ site từ host (UID 1000) | **PASS (với helper cho dir `0700`/`0755`)** | Cây `0775` (`wp-content-wp`) host `rm -rf` **PASS**. Thư mục PHP tự `mkdir(..., 0700)` hoặc `0755` cần chạy bước mở mask phía container (`UID site`) trước khi host `SafeRemoveAll` → sau đó `rm -rf` toàn bộ site1 **PASS**. |
| T9 | Phát hiện `/mnt/c` không hỗ trợ | **PASS** | `df -T /mnt/c` trả `9p` (WSL2 drvfs) → chặn ngay từ đầu. |

## Quyết định kiến trúc (ADR-004)

- **Trạng thái ADR-004:** **Accepted** (chứng minh khả thi trên ext4 WSL2 không cần `sudo`, không `chmod 777`, đảm bảo cách ly OS-level giữa các site).
- **Ràng buộc triển khai bắt buộc cho các task kế tiếp:**
  1. **`RT-01` (PHP image):** Cài sẵn gói `acl` (`setfacl`/`getfacl`) trong Dockerfile PHP của WooDev để hỗ trợ `fix-permissions` đầy đủ phía container.
  2. **`WP-01` (WordPress install):** Ghi rõ `define('FS_CHMOD_DIR', 0775);` và `define('FS_CHMOD_FILE', 0664);` trong `wp-config.php` để WordPress luôn giữ nguyên ACL `mask::rwx`.
  3. **`FS-01` (`woodev site fix-permissions <slug>`):** Thực thi an toàn 2 phía (không `sudo`, không `chmod 777`, không follow symlink):
     - Trên host (sửa các file do host tạo sau `unzip`/`cp -a`/`rsync -a`/`chmod`/`mv` từ `/tmp`):
       `setfacl -R -P -m u:<hostuid>:rwX,u:<siteuid>:rwX,g::---,o::---,m::rwx <site_dir>` và `setfacl -R -P -d -m ...` (bỏ qua `EPERM` trên file thuộc `<siteuid>`).
     - Trong PHP container (chạy dưới UID `<siteuid>` hoặc helper giới hạn đúng `/srv/sites/<slug>`, không follow symlink `-P`):
       `setfacl -R -P -m u:<hostuid>:rwX,u:<siteuid>:rwX,g::---,o::---,m::rwx /srv/sites/<slug>` và `setfacl -R -P -d -m ...` (hoặc `find -P ... -exec chmod g+rwX {} +`).
  4. **`SITE-08` (`site.delete`):** Trước khi gọi `fsutil.SafeRemoveAll` trên host, chạy bước tiền xử lý trong container (dưới UID `<siteuid>`, dùng `find /srv/sites/<slug> -xdev ! -type l -exec chmod u+rwX,g+rwX {} +`) để mọi thư mục `0700`/`0755` do plugin tạo đều có `mask::rwx`, sau đó host `SafeRemoveAll` xóa sạch an toàn không vượt symlink/mount boundary.

## Chưa kiểm chứng

- Mới kiểm chứng trên **AlmaLinux 9.8 WSL2 (ext4)**; chưa có môi trường Ubuntu WSL2/VM trên máy hiện tại (ghi nhận để kiểm chứng bổ sung ở checklist `REL-02`).
