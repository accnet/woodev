# WooDev — Shared Stack & Compose Generation Contract (`STK-01`)

> Nguồn: [ADR-003](../architecture/decisions.md) · [ADR-005](../architecture/decisions.md) · [ADR-008](../architecture/decisions.md) · [ADR-009](../architecture/decisions.md) · [ADR-010](../architecture/decisions.md) · [ADR-016](../architecture/decisions.md)
> Cập nhật lần cuối: 2026-12-05

Tài liệu chuẩn hóa model `stack.Spec` và hàm `stack.Render(spec) ([]byte, string, error)` dùng chung bởi `internal/stack`, `internal/runtime`, `internal/mounts`, và `internal/app`.

---

## 1. Go Contract (`internal/stack`)

```go
type Spec struct {
    ProjectName        string          // default "woodev" (test dùng "woodev-test-<agent>-<rand>")
    WorkspaceDir       string          // tuyệt đối, vd /home/user/WooDev
    HTTPPort           int             // mặc định 8080
    HTTPSPort          int             // mặc định 8443
    MailpitPort        int             // mặc định 8025
    AdminerEnabled     bool            // mặc định false
    AdminerPort        int             // mặc định 8081 (chỉ publish khi AdminerEnabled=true)
    LANAccess          bool            // mặc định false -> bind 127.0.0.1 + [::1]; true -> 0.0.0.0 + [::]
    PublishMariaDBPort int             // 0 = KHÔNG publish (mặc định ADR-016); >0 = 127.0.0.1:<port>:3306
    PublishRedisPort   int             // 0 = KHÔNG publish (mặc định ADR-016); >0 = 127.0.0.1:<port>:6379
    RestartPolicy      string          // mặc định "unless-stopped"
    DomainAliases      []string        // danh sách domain site gắn vào alias của service nginx (luôn giữ "nginx")
    PHPRuntimes        []PHPRuntimeSpec // danh sách PHP-FPM runtime services (vd php-8.3, php-8.2, php-8.3-debug)
    ExternalMounts     []ExternalMountSpec // thư mục code ngoài workspace (ADR-008)
    Images             ImagePins       // pin image tags (có mặc định an toàn)
}

func Render(spec Spec) (yamlBytes []byte, sha256Hex string, err error)
```

---

## 2. Quy tắc bắt buộc trong `compose.yaml` sinh ra

1. **Deterministic & Hash:** Mọi danh sách (`PHPRuntimes`, `DomainAliases`, `ExternalMounts`) được sắp xếp ổn định trước khi render. Hai `Spec` tương đương luôn tạo byte-for-byte cùng `compose.yaml` và cùng SHA-256 hash.
2. **Label quản lý:** Mọi service, network (`woodev_net`), và named volume (`woodev_mariadb`, `woodev_redis`, `woodev_fpm_sockets`) đều gắn `dev.woodev.managed=true` và `dev.woodev.project=<ProjectName>`.
3. **Chỉ mount thư mục (cấm mount file đơn):**
   - `workspace/sites` → `/srv/sites` (`:ro` trên `nginx`, `:rw` trên `php-*`).
   - `generated/nginx` → `/etc/nginx/conf.d:ro` trên `nginx`.
   - `state/ca` → `/etc/woodev-ca:ro` trên `nginx` và `php-*`.
   - `state/secrets` → `/run/woodev-secrets:ro` trên `mariadb` (`MARIADB_ROOT_PASSWORD_FILE=/run/woodev-secrets/mariadb_root_password`).
   - `generated/php/<runtime>/pools` → `/usr/local/etc/php-fpm.d:ro` và `generated/php/<runtime>/conf` → `/etc/woodev-php:ro` trên từng `php-*`.
   - `generated/valkey` → `/etc/valkey` trên `redis` (Valkey 8 ACL).
   - Named volume `woodev_fpm_sockets` → `/run/woodev-fpm` dùng chung giữa `nginx` và các `php-*` (ADR-005).
4. **An toàn mạng & port (ADR-009, ADR-016):**
   - `nginx` publish dual-stack `127.0.0.1` + `[::1]` cho `HTTPPort` và `HTTPSPort` (hoặc `0.0.0.0` + `[::]` nếu `LANAccess=true`), luôn giữ alias `nginx` trên `woodev_net`.
   - `mariadb`, `redis`, `php-*` **không** publish port ra host trừ khi người dùng bật rõ ràng (`PublishMariaDBPort > 0` / `PublishRedisPort > 0`, luôn bind `127.0.0.1`).
   - `mailpit` chỉ publish UI `127.0.0.1:<MailpitPort>:8025`; SMTP `1025` chỉ nội bộ trên `woodev_net`.
5. **Healthchecks & Pinned Images:**
   - `nginx:1.27-alpine`, `mariadb:11.4`, `valkey/valkey:8-alpine`, `axllent/mailpit:v1.31.6`, `adminer:4.8.1-standalone`, `woodev/php-<ver>:local`.
   - Mọi service đều có `healthcheck` tương thích `docker compose up -d --wait`.
