# WooDev — Wireframes (Low-Fi)

> Nguồn: [design-system.md](design-system.md) · [user-flows.md](../product/user-flows.md) · [/plan.md](../../plan.md) §5
> Cập nhật lần cuối: 2026-12-05

Wireframes cho toàn bộ màn hình chính của WooDev (MVP v0.1 + v1.0). Layout nhất quán trên `AppShell` (Sidebar 5 mục + Top Bar + Main Content + Global Bottom Drawer).

---

## 1. AppShell & Responsive Breakpoints

```text
Desktop (>= 1280px):
+------------------+------------------------------------------------------------------+
| [W] WooDev       | Stack: [● Healthy]  HTTP :8080  [Jobs: 1 running]  [◐] [?]       | <- TopBar (48px)
+------------------+------------------------------------------------------------------+
|  > Websites      |  <Page Header: Title + Primary CTA>                              |
|    Services      |  <Filter / Search Toolbar (if table)>                            |
|    Runtimes      |                                                                  |
|    Backups       |  <Main Workspace Content>                                        |
|    Settings      |                                                                  |
|                  |                                                                  |
|                  |                                                                  |
|  v0.1.0          |                                                                  |
+------------------+------------------------------------------------------------------+
| [>_ Terminal] [Logs] [Activity (1)]                     [Site: shop ▾] [▲ Expand]  | <- Bottom Drawer
+-------------------------------------------------------------------------------------+
```

- **Compact (`768px–1279px`):** Sidebar thu gọn còn `56px` (chỉ icon + tooltip); cột ít quan trọng trong bảng (ví dụ `Created`) ẩn dần, action gom vào menu `⋯`.
- **Narrow (`< 768px`):** Sidebar chuyển thành nút menu `☰` mở slide-over drawer; bảng cuộn ngang có cột tên site sticky.

---

## 2. First-Run Setup Wizard (`ONB-04`, `/onboarding`)

Không hiển thị sidebar đầy đủ (chỉ logo + bước 1/2/3) để giữ tập trung.

```text
+------------------------------------------------------------------------------+
|  [W] WooDev — Initial Setup              (1) Preflight  (2) Config  (3) Init |
+------------------------------------------------------------------------------+
|                                                                              |
|  STEP 1: System Preflight                                     [Re-check]     |
|  +------------------------------------------------------------------------+  |
|  | Check                  | Status    | Detail / Hint                     |  |
|  +------------------------+-----------+-----------------------------------+  |
|  | Docker Engine          | [● Pass]  | 29.9.1 (socket accessible)        |  |
|  | Docker Compose         | [● Pass]  | v5.6.0                            |  |
|  | Linux FS & POSIX ACL   | [● Pass]  | ext4 (/home), 863 GB free         |  |
|  | Host Port 80 / 3306    | [▲ Warn]  | Occupied by host nginx/MariaDB.   |  |
|  |                        |           | WooDev will use 8080/8443 safely. |  |
|  | Systemd User Service   | [● Pass]  | Available (autostart supported)   |  |
|  +------------------------------------------------------------------------+  |
|                                                         [Continue ->]        |
|                                                                              |
|  --- STEP 2: Configuration ------------------------------------------------  |
|  Workspace Path  [ /home/accnet/WooDev               ]  (ext4, ACL verified) |
|  HTTP Port       [ 8080 ]  (Available)   HTTPS Port [ 8443 ] (Available)     |
|  Domain Suffix   (●) .localhost (zero-config)   ( ) .test (hosts helper)     |
|  Default PHP     [ PHP 8.3 (Recommended)  ▾ ]                                |
|  Auto-start      [✓] Start WooDev stack automatically on WSL/login           |
|                                               [<- Back]  [Initialize Stack]  |
|                                                                              |
|  --- STEP 3: Initialize Stack (JobProgress via SSE) -----------------------  |
|  Initializing Shared LEMP Stack...                              [65%] [Stop] |
|  [✓] Create workspace & verify POSIX ACL                              (0.2s) |
|  [✓] Generate compose.yaml & validate                                 (0.4s) |
|  [⟳] Build default PHP 8.3 image (layer 6/9: installing extensions)   (42s)  |
|  [ ] Start stack containers & wait for healthy                               |
|  > Step log tail: ...                                                        |
+------------------------------------------------------------------------------+
```

---

## 3. Websites List (`SITE-05`, `/sites` — Default Page)

```text
+------------------------------------------------------------------------------+
| Websites (3)                                               [+ New Website]   |
+------------------------------------------------------------------------------+
| [ 🔍 Search name or domain... (/) ] [Status: All ▾] [PHP: All ▾]  [Sort ▾]   |
+------------------------------------------------------------------------------+
| SITE / DOMAIN             | TYPE | PHP  | STATUS            | ACTIONS        |
+---------------------------+------+------+-------------------+----------------+
| my-shop                   | Woo  | 8.3  | [● Ready]         | [↗] [Adm] [📁] |
| http://my-shop.localhost  |      |      | Stack: Healthy    | [</>] [⋯]      |
| :8080                     |      |      |                   |                |
+---------------------------+------+------+-------------------+----------------+
| client-blog               | WP   | 8.3  | [▲ Degraded]      | [↗] [Adm] [📁] |
| http://client-blog.local  |      |      | DB stopped        | [</>] [⋯]      |
| host:8080                 |      |      |                   |                |
+---------------------------+------+------+-------------------+----------------+
| staging-test              | WP   | 8.3  | [○ Disabled]      | [Enable] [⋯]   |
| staging-test.localhost    |      |      | Pool stopped      |                |
+---------------------------+------+------+-------------------+----------------+
Menu [⋯]: Details | Terminal | Logs | Fix Permissions | Disable/Enable | Delete
```

**Empty State (0 websites):**
```text
+------------------------------------------------------------------------------+
|                       [globe icon] No websites yet                           |
|   Your shared LEMP stack is healthy on port 8080. Create a WordPress or      |
|   WooCommerce site to start developing locally.                              |
|                            [+ Create your first website]                     |
+------------------------------------------------------------------------------+
```

---

## 4. Create Website Form (`SITE-04`, `/sites/new`)

```text
+------------------------------------------------------------------------------+
| <- Websites / New Website                                                    |
+------------------------------------------------------------------------------+
| Site Name *       [ My Shop                                      ]           |
| Slug              [ my-shop                                      ] (auto)    |
| Domain            [ my-shop                      ][ .localhost ▾ ]           |
|                   ✓ Available · Accessible at http://my-shop.localhost:8080  |
|                                                                              |
| Site Type         (●) WordPress   ( ) WordPress + WooCommerce                |
|                                                                              |
| [▸ Advanced Options]  (click to expand)                                      |
| +--------------------------------------------------------------------------+ |
| | WordPress Version  [ Latest (6.x) ▾ ]    PHP Runtime  [ PHP 8.3 ▾ ]      | |
| | Admin Username     [ admin          ]    Admin Email  [ dev@local.test ] | |
| | Debugging          [✓] Enable WP_DEBUG & WP_DEBUG_LOG                    | |
| +--------------------------------------------------------------------------+ |
|                                                                              |
|                                            [Cancel]   [Create Website]       |
+------------------------------------------------------------------------------+
```
*(Khi submit: khu vực form chuyển sang `JobProgress` inline có các bước provisioning, nút `Cancel`, và liên kết quay lại danh sách mà không hủy job.)*

---

## 5. Site Details — Header & 6 Tabs (`SITE-06`, `/sites/{slug}`)

```text
+------------------------------------------------------------------------------+
| <- Websites / my-shop   [● Ready]   [Stack: ● Healthy]                       |
| http://my-shop.localhost:8080   ·   PHP 8.3   ·   UID 20001                  |
|                     [Open Site ↗] [WP Admin ↗] [Folder] [IDE] [Disable] [⋯] |
+------------------------------------------------------------------------------+
| [Overview]  [PHP]  [Database]  [Mounts]  [Logs]  [Settings]                  |
+------------------------------------------------------------------------------+
```

### Tab 1: Overview (`v0.1`)
```text
+--------------------------------------+---------------------------------------+
| Access & WordPress                   | Database & Paths                      |
| Site URL    http://my-shop.local...: | DB Name     wp_my_shop          [Copy]|
| Admin URL   .../wp-admin         [↗] | DB User     u_my_shop           [Copy]|
| Admin User  admin             [Copy] | DB Pass     ••••••••••••  [👁] [Copy] |
| Admin Pass  •••••••••••• [👁] [Copy] | Host (net)  mariadb:3306        [Copy]|
| Mailpit     http://127.0.0.1:8025[↗] | Docroot     ~/WooDev/sites/my-s.[Copy]|
+--------------------------------------+---------------------------------------+
| Quick Developer Controls                                                     |
| WP_DEBUG          [● On ]  Write errors to sites/my-shop/logs/debug.log      |
| WP_DEBUG_DISPLAY  [○ Off]  Hide errors from rendered HTML                    |
| WP_ENVIRONMENT    [ local ▾ ]                                                |
+------------------------------------------------------------------------------+
```

### Tab 2: PHP (`v0.1`: thông tin runtime + basic ini / `v1.0`: switch version, pool tuning, Xdebug)
```text
+------------------------------------------------------------------------------+
| Runtime Version     [ PHP 8.3 ▾ ]  [Switch Version (v1.0)]                   |
| Xdebug Profile      [○ Off]  (Moves pool to php83-debug — v1.0)              |
+------------------------------------------------------------------------------+
| Pool Settings (Site-level only — does not affect other sites)                |
| memory_limit        [ 256M ]     upload_max_filesize [ 64M ]                 |
| max_execution_time  [ 120  ]s    pm.max_children     [ 5   ]  (pm=ondemand)  |
| Custom INI          ~/WooDev/sites/my-shop/conf/php/custom.ini   [Open IDE]  |
|                                                             [Save & Reload]  |
+------------------------------------------------------------------------------+
```

### Tab 3: Database (`v0.1`: trạng thái khả dụng v1.0 + connection info / `v1.0`: đầy đủ)
```text
+------------------------------------------------------------------------------+
| Database: wp_my_shop  ·  Size: 18.4 MB  ·  Charset: utf8mb4                  |
| [Open Adminer ↗]  [Export SQL (.sql.gz)]  [Import SQL...]  [Reset DB (⚠)]   |
+------------------------------------------------------------------------------+
| Connection Info (KeyValue)  |  Recent DB Operations / Safety Backups         |
+------------------------------------------------------------------------------+
```

### Tab 4: Mounts (`v0.1`: thông báo khả dụng ở v1.0 / `v1.0`: quản lý external mounts)
```text
+------------------------------------------------------------------------------+
| External Plugin / Theme Mounts                                [+ Add Mount]  |
+------------------------------------------------------------------------------+
| HOST PATH                    | TARGET IN SITE            | MODE | STATUS     |
| ~/projects/my-woo-plugin     | wp-content/plugins/my-woo | rw   | [● Active] |
+------------------------------------------------------------------------------+
| Note: Adding/removing mounts recreates shared PHP & Nginx containers.        |
+------------------------------------------------------------------------------+
```

### Tab 5: Logs (`v0.1`, dùng chung `LogViewer`)
```text
+------------------------------------------------------------------------------+
| Source: [WP debug.log ▾]  Level: [All ▾]  [🔍 Filter...]  [● Follow] [⬇]     |
+------------------------------------------------------------------------------+
| 2026-12-05 06:12:01 [NOTICE] Undefined variable $total in cart.php:42        |
| 2026-12-05 06:12:04 [FATAL ] Uncaught TypeError: ... (highlighted red row)   |
+------------------------------------------------------------------------------+
```

### Tab 6: Settings (`v0.1` subset + Danger Zone)
```text
+------------------------------------------------------------------------------+
| Domain & Hosts      my-shop.localhost (Zero-config · Loopback OK)            |
| Custom Nginx Conf   ~/WooDev/sites/my-shop/conf/nginx/custom.conf [Open IDE] |
| Permissions         UID 20001 + POSIX default ACL          [Fix Permissions] |
+------------------------------------------------------------------------------+
| Danger Zone (1px red border)                                                 |
| Disable Website     Stops PHP pool & shows disabled page   [Disable Website] |
| Delete Website      Removes DB, pool, vhost & site folder  [Delete Website]  |
+------------------------------------------------------------------------------+
```

---

## 6. Services Page (`STK-04`, `/services`)

```text
+------------------------------------------------------------------------------+
| Shared LEMP Services            [Start Stack]  [Restart Stack]  [Stop Stack] |
+------------------------------------------------------------------------------+
| SERVICE   | STATUS      | HEALTH    | IMAGE               | PORTS   | ACT    |
+-----------+-------------+-----------+---------------------+---------+--------+
| nginx     | [● Running] | Healthy   | nginx:1.27-alpine   | 8080    | [↻][📋]|
| php-8.3   | [● Running] | Healthy   | woodev/php:8.3-a1b2 | internal| [↻][📋]|
| mariadb   | [● Running] | Healthy   | mariadb:11.4        | internal| [↻][📋]|
| redis     | [● Running] | Healthy   | valkey/valkey:8     | internal| [↻][📋]|
| mailpit   | [● Running] | Healthy   | axllent/mailpit     | 8025 [↗]| [↻][📋]|
+------------------------------------------------------------------------------+

Impact Analysis Dialog (khi bấm Restart/Stop service):
+--------------------------------------------------------+
| Restart php-8.3?                                   [X] |
+--------------------------------------------------------+
| This is a shared runtime container. Restarting it will |
| briefly interrupt 3 active websites (~2-4 seconds):    |
|  • my-shop.localhost                                   |
|  • client-blog.localhost                               |
|  • demo-woo.localhost                                  |
|                                                        |
|                         [Cancel]   [Restart php-8.3]   |
+--------------------------------------------------------+
```

---

## 7. Runtimes, Backups & Settings Pages

### Runtimes (`/runtimes` — v0.1 hiển thị runtime mặc định read-only; v1.0 full `RT-13`)
```text
+------------------------------------------------------------------------------+
| PHP Runtimes                                            [+ Install Runtime]  |
+------------------------------------------------------------------------------+
| RUNTIME | STATUS      | SITES USING | EXTENSIONS / PROFILE   | ACTIONS       |
| PHP 8.3 | [● Running] | 3 sites     | Default · OPcache on   | [Configure]   |
| PHP 8.1 | [○ Stopped] | 0 sites     | Installed              | [Start][Del]  |
+------------------------------------------------------------------------------+
```

### Backups (`/backups` — v0.1 thông báo v1.0 + danh sách SQL export xóa site nếu có; v1.0 full `BKP-05`)
```text
+------------------------------------------------------------------------------+
| Backups (Storage: 412 MB in ~/WooDev/backups)             [+ Create Backup]  |
+------------------------------------------------------------------------------+
| SITE    | TYPE | CREATED          | SIZE   | VERIFIED  | ACTIONS             |
| my-shop | Full | 2026-12-05 05:30 | 124 MB | [● Valid] | [Restore][Verify][🗑]|
+------------------------------------------------------------------------------+
```

### Settings (`/settings` — `SET-01` MVP subset + `SET-02` v1.0)
```text
+------------------------------------------------------------------------------+
| System Settings                                                              |
+------------------------------------------------------------------------------+
| Workspace & Paths (read-only after init)                                     |
|   Workspace   /home/accnet/WooDev   ·   Backups   /home/accnet/WooDev/backups|
| Network & Ports                                                              |
|   HTTP Port [ 8080 ]  HTTPS Port [ 8443 ]  (Read-only once sites exist)      |
|   Default Domain Suffix   [ .localhost ▾ ]                                   |
| Defaults & Behavior                                                          |
|   Default PHP Runtime     [ PHP 8.3 ▾ ]                                      |
|   Auto-start Stack        [✓] Enabled (systemd user unit active)             |
|   Default IDE Command     [ code      ]                                      |
| Appearance                ( ) Light   ( ) Dark   (●) System                  |
| Diagnostics               AlmaLinux 9.8 (WSL2) · Docker 29.9.1  [Copy Info]  |
|                                                               [Save Changes] |
+------------------------------------------------------------------------------+
```

---

## 8. Global Bottom Drawer (`FND-10`, `FND-11`, `LOG-02`, `LOG-03`, `TERM-02`)

```text
+------------------------------------------------------------------------------+
| [>_ Terminal]  [Logs]  [Activity (1 running)]       [+ WP-CLI] [Clear] [▼]   |
+------------------------------------------------------------------------------+
| (Tab Terminal):                                                              |
| [my-shop (uid 20001) x]  [client-blog x]  [+ New Tab ▾]                      |
| my-shop:/srv/sites/my-shop/public$ wp plugin list                            |
| +-------------+----------+--------+---------+                                |
| | name        | status   | update | version |                                |
| +-------------+----------+--------+---------+                                |
+------------------------------------------------------------------------------+
| (Tab Activity):                                                              |
| JOB                   | TARGET   | STATUS      | PROGRESS | TIME   | ACT     |
| site.create           | my-shop  | [⟳ Running] | ████░ 72%| 14s    | [Stop]  |
| stack.restart         | php-8.3  | [● Done]    | 100%     | 2m ago | [View]  |
| site.create           | bad-site | [✕ Rolled]  | Failed   | 8m ago | [Retry] |
+------------------------------------------------------------------------------+
```
