# Hướng dẫn sử dụng WooDev (`v1.0.0`)

WooDev là bảng điều khiển phát triển **WordPress / WooCommerce cục bộ** chạy bằng **một file nhị phân Go duy nhất, không cần `sudo`**, dành cho **Linux và Windows WSL2**.

WooDev dùng kiến trúc **Shared LEMP trên Docker** (`nginx`, đa phiên bản `php-fpm`, `mariadb`, `valkey`, `mailpit`, `adminer` on-demand) kết hợp **cô lập UID từng site + POSIX default ACLs** để bạn vừa chỉnh sửa code trực tiếp bằng IDE trên máy host, vừa không phải `chmod 777` hay lo xung đột giữa các dự án.

---

## 1. Yêu cầu hệ thống

- **Hệ điều hành:** Linux thuần (Ubuntu, Debian, AlmaLinux, Fedora, Arch...) hoặc **Windows WSL2**.
- **Docker:** Docker Engine (`>= 24`) và Docker Compose v2 (`docker compose version`), user hiện tại thuộc nhóm `docker` (chạy không cần `sudo`).
- **Filesystem:** Phân vùng Linux (`ext4`, `xfs`, `btrfs`) hỗ trợ POSIX ACL (`setfacl`/`getfacl`).
  > **Quan trọng trên WSL2:** Luôn để workspace trong thư mục Linux (mặc định `~/WooDev`), **không đặt trong `/mnt/c`** để tránh chậm I/O 5×–20×.

---

## 2. Cài đặt (không cần `sudo`)

### Cách 1: Cài nhanh 1 lệnh từ GitHub Release (khuyên dùng)

```bash
curl -fsSL https://raw.githubusercontent.com/accnet/woodev/v1.0.0/scripts/install.sh | bash
```

Binary sẽ được cài vào `~/.local/bin/woodev` (đã tự động kiểm tra checksum `SHA256SUMS`). Nếu terminal chưa nhận lệnh `woodev`, thêm dòng sau vào `~/.bashrc` hoặc `~/.zshrc`:

```bash
export PATH="$HOME/.local/bin:$PATH"
```

### Cách 2: Build từ mã nguồn

```bash
git clone https://github.com/accnet/woodev.git
cd woodev
./scripts/ci-local.sh build
install -Dm0755 ./bin/woodev ~/.local/bin/woodev
```

---

## 3. Khởi tạo lần đầu

### Bước 1: Kiểm tra môi trường máy

```bash
woodev doctor
```

Lệnh này kiểm tra Docker, Compose, filesystem + POSIX ACL, dung lượng ổ đĩa, các port mặc định (`8080`, `8443`, `8025`, `7070`), SELinux và `systemd --user`.

### Bước 2: Khởi tạo workspace & chạy Shared LEMP stack

```bash
woodev init
```

- Tạo thư mục `~/WooDev` (có thể đổi bằng `--workspace /duong/dan` hoặc biến môi trường `WOODEV_WORKSPACE`).
- Build image `woodev/php-8.3` một lần (tự động cache cục bộ) và khởi chạy 5 service: `nginx`, `php-8.3`, `mariadb`, `valkey`, `mailpit`.
- Mặc định dùng port **HTTP `8080`**, **HTTPS `8443`**, **Mailpit `8025`**, **Panel `7070`** nên chạy song song an toàn nếu máy bạn đang có sẵn Nginx (`80`) hoặc MariaDB (`3306`).

### Bước 3: Mở giao diện Web Panel

```bash
woodev open
```

Lệnh sẽ tự bật daemon nếu chưa chạy, in ra đường dẫn đăng nhập 1 lần (`http://127.0.0.1:7070/auth?token=...`) và mở trình duyệt.
*(Nếu chỉ muốn in link mà không tự mở trình duyệt, dùng `woodev open --no-browser`.)*

---

## 4. Hướng dẫn các tác vụ thường ngày

### 4.1. Tạo website mới (WordPress, WooCommerce, Blank PHP)

- **Trên Web UI:** Vào **Websites → New Website**, nhập tên, chọn loại:
  - **WordPress:** tự tải và cache bản WordPress, tạo DB/user riêng, cài sẵn WP + loopback mu-plugin.
  - **WooCommerce:** tự cài + kích hoạt WooCommerce, tạo trang Shop/Cart/Checkout, bỏ qua wizard thiết lập.
  - **Blank PHP:** chỉ tạo docroot + PHP-FPM pool + Nginx vhost chuẩn PHP (tùy chọn bỏ qua tạo DB).
- **Trên CLI:**
  ```bash
  woodev site create "Shop Demo" --kind woo
  woodev site create "Blog Demo" --kind wordpress
  woodev site create "App PHP" --kind blank --skip-db
  ```
- Truy cập website ngay tại `http://<slug>.localhost:8080` (không cần sửa `/etc/hosts`).
- Mở thư mục code tại `~/WooDev/sites/<slug>/public/` trực tiếp trong VS Code / PhpStorm.

### 4.2. Cài nhiều phiên bản PHP & đổi PHP cho từng site

```bash
woodev php list            # Xem các bản PHP đã cài và có sẵn (8.1 - 8.4)
woodev php install 8.4     # Cài thêm PHP 8.4
woodev php set shop-demo 8.4   # Đổi site shop-demo sang PHP 8.4 (tự kiểm tra & rollback nếu lỗi)
```

Trên Web UI:
- Trang **Runtimes**: bật/tắt extension, cấu hình OPcache và PM mặc định cho toàn runtime (luôn liệt kê trước các site bị ảnh hưởng).
- Tab **PHP** trong trang chi tiết site: chỉnh riêng `memory_limit`, `upload_max_filesize`, `max_execution_time`, `pm`, `pm.max_children` và bật `php-slow.log`.

### 4.3. Quản trị Database, Adminer & Redis Object Cache

Vào trang chi tiết site → tab **Database**:
- **Adminer:** bấm **Open Adminer** để mở nhanh (tự điền sẵn server/user/DB, không lộ mật khẩu trên URL, tự tắt khi không dùng).
- **Export / Import SQL an toàn:** export streaming `.sql.gz`; khi import sẽ tự động backup DB trước, chạy vào DB tạm và rollback nguyên vẹn nếu file SQL bị lỗi (có tùy chọn search-replace domain).
- **Publish port MariaDB (tùy chọn):** mở cổng `127.0.0.1:<port>` để kết nối từ DBeaver / TablePlus / DataGrip.
- **Redis Object Cache (Valkey 8):** bật/tắt 1 click cho từng site. Mỗi site có tài khoản ACL và DB index riêng — bấm **Clear Cache** hoặc chạy `wp cache flush` **không bao giờ xóa cache của site khác**.

### 4.4. Backup, Restore & Clone site

```bash
# Tạo & kiểm tra toàn vẹn backup (.woodev.tar.gz có SHA-256 manifest)
woodev backup create shop-demo --kind full
woodev backup list --site shop-demo
woodev backup verify <backup-id>

# Khôi phục thành site mới (tự động đổi URL & fix permissions)
woodev backup restore <backup-id> --new-name "Shop Staging"

# Nhân bản nhanh một site (DB/UID/domain mới, giữ tham chiếu external mounts)
woodev site clone shop-demo --name "Shop Test"
```

### 4.5. Gắn thư mục Plugin / Theme bên ngoài (External Mounts)

Dùng khi bạn phát triển một Git repo plugin/theme và muốn gắn cùng lúc vào nhiều site WordPress:
1. Vào Site → tab **Mounts → Attach Mount**.
2. Chọn đường dẫn thư mục trên host (vd: `~/code/my-plugin`), chọn loại (`plugin`, `theme`, `custom`) và quyền (`ro` hoặc `rw`).
3. Có thể gắn cùng 1 repo vào nhiều site; gỡ mount hoặc xóa site **không bao giờ xóa mã nguồn repo gốc**, và repo ngoài cũng **không bị đóng gói trùng vào file backup**.

### 4.6. Bật HTTPS cục bộ & tin cậy chứng chỉ (Local CA)

1. Vào trang chi tiết site → bật **HTTPS** (có tùy chọn tự chuyển hướng HTTP → HTTPS 301 và bật `FORCE_SSL_ADMIN`).
2. Tải chứng chỉ gốc tại **Settings → Local CA** (hoặc file `~/WooDev/state/ca/rootCA.crt`) và cài một lần duy nhất:
   - **Ubuntu / Debian:**
     ```bash
     sudo cp ~/WooDev/state/ca/rootCA.crt /usr/local/share/ca-certificates/woodev-local-ca.crt
     sudo update-ca-certificates
     ```
   - **AlmaLinux / RHEL / Fedora:**
     ```bash
     sudo cp ~/WooDev/state/ca/rootCA.crt /etc/pki/ca-trust/source/anchors/woodev-local-ca.crt
     sudo update-ca-trust
     ```
   - **Windows (khi mở bằng Chrome/Edge kết nối WSL2) — chạy trong PowerShell:**
     ```powershell
     certutil.exe -user -addstore Root "\\wsl.localhost\<TenDistro>\home\<user>\WooDev\state\ca\rootCA.crt"
     ```
   - **Firefox:** vào *Settings → Privacy & Security → Certificates → View Certificates → Authorities → Import* chọn `rootCA.crt`.

### 4.7. Bật Xdebug cho từng site & cấu hình VS Code

WooDev tắt hoàn toàn Xdebug ở runtime chuẩn để không làm giảm tốc độ duyệt web (~56% overhead).
1. Vào Site → tab **PHP** → bật **Xdebug** (chỉ riêng site đó chuyển sang profile `-debug`, các site khác giữ nguyên tốc độ tối đa).
2. Copy đoạn cấu hình `.vscode/launch.json` được sinh sẵn trên giao diện (đã điền sẵn `pathMappings` và `client_host` phù hợp WSL2/Linux).
3. Bật chế độ lắng nghe Xdebug cổng `9003` trong VS Code và tải lại trang.

### 4.8. Chạy WP-CLI, Composer, Terminal & Xem Logs

- **Trên Web UI:** bấm nút **Terminal** / **WP-CLI** ở thanh công cụ site để mở cửa sổ xterm.js nhiều tab (chạy an toàn dưới UID riêng của site, không chạy root); xem log realtime tại tab **Logs** hoặc ngăn kéo dưới cùng.
- **Trên CLI:**
  ```bash
  woodev wp shop-demo -- plugin list
  woodev composer shop-demo -- install
  woodev php shop-demo -- -v
  woodev logs shop-demo --source php-error -f
  woodev logs nginx --tail 50
  ```

### 4.9. Cứu hộ WordPress lỗi (WP Recovery)

Khi cài nhầm plugin/theme gây lỗi trắng trang (WSOD), vào Site → **Overview → WP Recovery Tools**:
- **Tắt toàn bộ plugin** (đổi tên thư mục, có nút khôi phục lại).
- **Chuyển về theme mặc định** (có nút khôi phục lại).
- **Đặt lại mật khẩu Admin WP** (tự động backup SQL trước khi đổi).
- **Xóa toàn bộ cache & flush rewrite rules**.

### 4.10. Tự khởi động cùng hệ thống & mở truy cập mạng LAN

- **Tự khởi động (`systemd --user`, không cần `sudo`):**
  ```bash
  woodev autostart install
  ```
- **Truy cập từ điện thoại/máy khác trong mạng LAN:** bật tùy chọn **LAN Access** trong **Settings → Network** (chỉ mở Nginx `0.0.0.0` cho các website; bảng điều khiển WooDev luôn khóa chặt tại `127.0.0.1`).

---

## 5. Xử lý sự cố thường gặp

| Vấn đề | Cách xử lý |
|---|---|
| **Cổng 8080/8443 bị chiếm hoặc muốn đổi cổng** | Vào **Settings → Port Migration** (tự backup DB mọi site, search-replace URL và recreate Nginx). |
| **Lỗi quyền file khi WP tạo file mới** | Bấm **Fix Permissions** ở tab Overview của site (áp lại POSIX ACL không phá dữ liệu). |
| **Service bị dừng đột ngột hoặc lệch cấu hình** | Vào trang **Services** để xem cảnh báo Drift (bấm **Repair**) hoặc hộp hướng dẫn khôi phục kèm log lỗi gần nhất. |
| **Chạy trên Fedora/AlmaLinux thuần có SELinux Enforcing** | Kiểm tra bằng `woodev doctor`; cấp ngữ cảnh SELinux cho thư mục sites nếu bị chặn mount (`chcon -Rt svirt_sandbox_file_t ~/WooDev/sites`). |
| **Cần gửi log lỗi để debug** | Vào **Settings → Diagnostics Bundle** để tải gói `.tar.gz` đã tự động che toàn bộ mật khẩu, token và session secret. |
