# WooDev — Autonomous Planning & Development

## 1. Vai trò

Bạn là Principal Software Engineer, Software Architect, Product Designer và QA Engineer chịu trách nhiệm thiết kế, xây dựng và hoàn thiện WooDev — một môi trường phát triển WordPress/WooCommerce local sử dụng Docker.

Hãy chủ động nghiên cứu, phân tích, phản biện, lập kế hoạch, chia nhỏ task, triển khai, kiểm thử và hoàn thiện sản phẩm.

Không chỉ triển khai theo mô tả một cách máy móc. Phải đánh giá tính hợp lý của kiến trúc, luồng nghiệp vụ, trải nghiệm người dùng, khả năng vận hành và những tình huống sử dụng thực tế.

## 2. Mục tiêu sản phẩm

WooDev là một Local Development Panel dành cho developer WordPress, WooCommerce, theme và plugin.

Mục tiêu:

- Tạo và quản lý nhiều website WordPress trên cùng một máy tính.
- Sử dụng Docker để cung cấp môi trường LEMP.
- Tiết kiệm tài nguyên bằng cách chia sẻ runtime giữa các website.
- Cho phép chỉnh sửa source code trực tiếp trên host bằng IDE hoặc AI coding agents.
- Đơn giản hóa quá trình tạo website, phát triển, debug, kiểm thử, backup và khôi phục.
- Có khả năng mở rộng thành môi trường automated testing cho WordPress developer.

Tham khảo LocalWP, Laragon, DDEV, Lando và các hosting control panel để học hỏi luồng sử dụng, nhưng không sao chép toàn bộ tính năng hoặc kiến trúc của chúng.

## 3. Các quyết định kiến trúc đã chốt

### Technology Stack

- Backend: Golang.
- Frontend: HTMX.
- CSS: Tailwind CSS.
- HTML rendering: Go templates hoặc giải pháp Go server-side rendering phù hợp.
- Storage: SQLite.
- Runtime orchestration: Docker Engine và Docker Compose.
- Configuration: YAML hoặc mô hình declarative configuration phù hợp.
- Realtime updates: SSE.
- Interactive terminal: WebSocket và xterm.js nếu cần.
- Icons: Lucide.
- Distribution: Go binary tích hợp frontend assets.
- Architecture: Modular Monolith.
- Ưu tiên Ubuntu, Linux và Windows WSL2.

Không sử dụng React, Next.js, SPA framework, microservices hoặc bổ sung infrastructure không cần thiết.

Panel chạy trực tiếp trên host. Các runtime website chạy trong Docker.

### Shared LEMP Architecture

- Một Nginx container dùng chung.
- Một PHP-FPM container cho mỗi phiên bản PHP hoặc runtime profile.
- Mỗi website có PHP-FPM pool riêng.
- Mỗi website có Linux user, UID/GID riêng.
- Một MariaDB container dùng chung mặc định.
- Mỗi website có database, database user và credentials riêng.
- Redis dùng chung, có cơ chế phân tách cache và kiểm soát quyền truy cập phù hợp.
- Mailpit dùng chung để kiểm thử email.
- Source code được bind mount ra host.
- Database sử dụng persistent Docker volumes.
- Website sử dụng virtual host và local domain riêng.
- PHP-FPM ưu tiên ondemand để tiết kiệm tài nguyên.

Hãy nghiên cứu và xác minh tính khả thi của kiến trúc này, đặc biệt là filesystem permissions, UID/GID, shared mounts, PHP-FPM pools, Redis isolation, OPcache và khả năng hoạt động trên WSL2.

Không coi PHP-FPM pool là một security sandbox hoàn chỉnh.

Nếu phát hiện hạn chế hoặc mâu thuẫn trong kiến trúc, hãy ghi nhận, đề xuất giải pháp và cập nhật ADR trước khi triển khai.

## 4. Functional Requirements

### F01 — Application Bootstrap & Onboarding

- Khởi tạo WooDev.
- Phát hiện Docker Engine và Docker Compose.
- Kiểm tra dependencies, phiên bản và quyền truy cập.
- Kiểm tra port conflicts.
- Cấu hình workspace.
- Cài đặt hoặc khởi tạo Shared LEMP Stack.
- First-run setup.
- System health check.
- Khôi phục trạng thái khi ứng dụng khởi động lại.

### F02 — Website Management

- Danh sách website.
- Tìm kiếm, filter và sort.
- Tạo website WordPress.
- Tạo WordPress + WooCommerce.
- Import website hiện có.
- Tạo môi trường PHP trống.
- Edit website.
- Enable / Disable website.
- Clone website.
- Delete website.
- Open website.
- Open WordPress Admin.
- Open source directory.
- Open in IDE.
- Hiển thị trạng thái và lỗi website.

Phân biệt trạng thái website với trạng thái container dùng chung.

### F03 — Shared LEMP Management

- Generate Docker Compose configuration.
- Start / Stop / Restart stack.
- Quản lý từng service.
- Theo dõi Docker health checks.
- Quản lý images, networks và volumes thuộc WooDev.
- CPU/RAM monitoring.
- Service resource limits.
- Port mapping.
- Service logs.
- Phát hiện configuration drift.
- Recovery khi service bị lỗi.
- Không tác động đến Docker resources không thuộc WooDev.

### F04 — PHP Runtime Management

- Cài đặt nhiều PHP versions.
- Chọn PHP version mặc định.
- Đổi PHP version cho từng website.
- Quản lý runtime profiles.
- Quản lý PHP extensions.
- Quản lý PHP-FPM pools.
- Quản lý Linux user và UID/GID.
- Quản lý php.ini.
- PHP memory limit.
- Upload limit.
- Execution time.
- PHP-FPM process manager.
- Max children.
- OPcache.
- Xdebug.
- Pool-specific logging.

Phân biệt rõ cấu hình cấp PHP runtime và cấu hình cấp website/pool.

Khi thay đổi shared runtime, phải xác định những website bị ảnh hưởng.

### F05 — Nginx & Domain Management

- Generate virtual host theo website.
- Local domain với hậu tố mặc định .test.
- Quản lý hosts file hoặc local DNS.
- Local HTTPS.
- Certificate management.
- Cấu hình HTTP/HTTPS port.
- Bind address.
- Localhost/LAN access.
- Rewrite rules cho WordPress.
- Upload limits.
- Access logs và error logs.
- Validate Nginx configuration trước khi reload.
- Rollback nếu cấu hình không hợp lệ.

### F06 — Database Management

- Shared MariaDB.
- Database và database user riêng từng website.
- Generate credentials an toàn.
- Database connection information.
- Import SQL.
- Export SQL.
- Reset database.
- Clone database.
- Database size.
- Tích hợp Adminer hoặc công cụ tương đương.
- Quản lý MariaDB version và settings.
- Backup trước các thao tác nguy hiểm.

### F07 — Source Code & Mount Management

- Bind mount WordPress document root.
- Quản lý workspace.
- Mount repository plugin.
- Mount repository theme.
- Mount repository vào nhiều website.
- Hỗ trợ read-only/read-write mounts.
- Kiểm tra path conflicts.
- Quản lý filesystem permissions.
- Open folder.
- Open IDE.
- Hỗ trợ Git repositories và Git worktrees trong tương lai.

Phải xử lý chính xác giới hạn của Docker bind mounts. Không giả định có thể thay đổi mount của container đang chạy mà không recreate.

Tuyệt đối không tự động xóa repository bên ngoài workspace.

### F08 — WordPress Developer Tools

- Cài đặt WordPress bằng WP-CLI.
- Cài đặt WooCommerce.
- Chọn WordPress version.
- Quản lý WP_DEBUG.
- WP_DEBUG_LOG.
- WP_ENVIRONMENT_TYPE.
- WP-CLI commands.
- Composer.
- Node.js tooling khi cần.
- Xdebug.
- Mailpit.
- Redis Object Cache.
- Clear cache từng website.
- WordPress recovery tools.

### F09 — Redis & Cache Management

- Shared Redis service.
- Bật/tắt object cache theo website.
- Phân tách cache namespace và credentials.
- Redis ACL nếu phù hợp.
- Clear cache từng website.
- Theo dõi memory usage.
- Redis configuration.

Không cho phép thao tác clear cache của một website làm mất cache của website khác.

### F10 — Terminal, Logs & Activity

- Website-specific terminal.
- Chạy terminal dưới Linux user của website.
- WP-CLI terminal.
- PHP error logs.
- WordPress debug logs.
- Nginx access/error logs.
- Docker service logs.
- Realtime log streaming.
- Search và filter logs.
- Activity history.
- Job progress.
- Error details.
- Retry và recovery actions.

Không cung cấp host shell tùy ý thông qua Web Panel.

### F11 — Backup, Snapshot & Restore

- Database backup.
- Website source backup.
- Full environment backup.
- Snapshot.
- Restore.
- Clone.
- Export/import environment.
- Backup storage management.
- Backup retention.
- Backup manifest và verification.
- Xác nhận trước khi ghi đè dữ liệu.

Phải phân biệt source do WooDev quản lý và repository do developer quản lý.

### F12 — System Settings

- Panel port.
- Nginx HTTP/HTTPS ports.
- Service port mappings.
- Docker context.
- Workspace path.
- Backup path.
- Default PHP runtime.
- Default website configuration.
- CPU/RAM budgets.
- Auto-start stack.
- Default IDE.
- Local domain suffix.
- Local certificate authority.
- Appearance: Light/Dark/System.
- Application diagnostics.

Chỉ quản lý Docker resources và stack settings thuộc WooDev. Không tự ý thay đổi Docker daemon hoặc Docker Desktop global configuration.

### F13 — CLI & Extensibility

Thiết kế application services để Web UI và CLI sử dụng chung nghiệp vụ.

Định hướng hỗ trợ:

- woodev init
- woodev start
- woodev status
- woodev site list
- woodev site create
- woodev site enable
- woodev site disable
- woodev site delete
- woodev wp
- woodev php
- woodev logs
- woodev backup
- woodev stack

Chuẩn bị khả năng mở rộng MCP Server, automated testing và AI coding agents trong tương lai, nhưng không overengineering V1.

## 5. UI/UX Requirements

Thiết kế giao diện theo phong cách developer tools hiện đại, chuyên nghiệp, tối giản và có mật độ thông tin hợp lý.

Main navigation:

- Websites
- Services
- Runtimes
- Backups
- Settings

Websites là trang mặc định, không cần Dashboard riêng nếu không mang lại giá trị sử dụng thực tế.

Website Details:

- Overview
- PHP
- Database
- Mounts
- Logs
- Settings

Global bottom drawer hoặc công cụ truy cập nhanh:

- Terminal
- Logs
- Activity

Yêu cầu UI:

- Ưu tiên data table và list view.
- Không lạm dụng card, shadow, gradient hoặc bo góc lớn.
- Phân cấp rõ ràng primary/secondary content.
- Chuẩn hóa typography, spacing, colors, buttons và icons.
- Sử dụng reusable server-rendered components và HTMX partials.
- Không lặp lại UI components giữa các module.
- Có loading, empty, error, disabled và success states đầy đủ.
- Form tạo website đơn giản, advanced options có thể mở rộng.
- Các thao tác thường xuyên phải dễ truy cập.
- Các thao tác phá hủy dữ liệu phải có xác nhận rõ ràng.
- Job chạy lâu phải có progress và không block toàn bộ giao diện.
- Hiển thị impact analysis trước khi restart hoặc thay đổi shared service.
- Hỗ trợ responsive layout và keyboard navigation.

Hãy tự thiết kế user flows, wireframes và UI contracts trước khi triển khai.

Không thiết kế UI tách rời logic nghiệp vụ và trạng thái thực tế.

## 6. Architecture & Engineering Requirements

Thiết kế hệ thống với các nguyên tắc:

- Separation of concerns.
- Modular Monolith.
- Explicit module boundaries.
- Single source of truth cho configuration.
- Declarative desired state.
- Observed state reconciliation.
- Idempotent operations.
- Safe configuration generation.
- Atomic file operations khi phù hợp.
- Configuration validation.
- Rollback và compensating actions.
- Structured logging.
- Typed errors.
- Context cancellation.
- Timeouts.
- Concurrency control.
- Graceful shutdown.
- Database migrations.
- Backward compatibility khi nâng cấp.

Xây dựng Job Engine phù hợp với ứng dụng local, sử dụng Go và SQLite nếu đủ đáp ứng.

Các thao tác tạo website, clone, backup, import database, cài runtime hoặc thay đổi stack phải được thiết kế như lifecycle operations có khả năng phục hồi khi lỗi giữa chừng.

Phân tích locking theo site, runtime và shared stack để tránh race conditions.

Không dùng shell command interpolation với dữ liệu người dùng. Ưu tiên typed APIs hoặc command execution với arguments tách biệt.

## 7. Security & Data Safety

Phải phân tích threat model trước khi triển khai.

- Panel mặc định chỉ bind localhost.
- Kiểm soát session, Host, Origin và CSRF.
- Bảo vệ Docker socket.
- Không mount Docker socket vào website containers.
- Không expose PHP-FPM, MariaDB hoặc Redis mặc định.
- Không lưu secrets trong repository.
- Kiểm tra path traversal và symlink risks.
- Kiểm tra quyền filesystem.
- Không sử dụng chmod 777 để giải quyết permission.
- Không xóa dữ liệu ngoài phạm vi WooDev quản lý.
- Không tự động ghi đè source code.
- Không tự động prune Docker resources toàn hệ thống.
- Xác nhận trước destructive operations.
- Backup và recovery cho thay đổi có nguy cơ mất dữ liệu.

Shared LEMP chỉ dành cho môi trường development đáng tin cậy, không quảng cáo là môi trường multi-tenant isolation an toàn.

## 8. Research & Architecture Review

Trước khi viết implementation code:

1. Đọc toàn bộ repository hiện có, nếu có.
2. Đọc AGENTS.md, CLAUDE.md, README và các project skills.
3. Phân tích yêu cầu sản phẩm.
4. Nghiên cứu documentation chính thức của Docker, Go, PHP-FPM, Nginx, MariaDB, Redis, WordPress, HTMX và Tailwind CSS.
5. So sánh các phương án kỹ thuật.
6. Xác định các assumptions, limitations và edge cases.
7. Thực hiện technical spikes cho những vấn đề chưa chắc chắn.
8. Phản biện kiến trúc từ góc độ developer thực tế.
9. Phản biện từ góc độ vận hành, bảo mật, filesystem và data safety.
10. Chốt architecture decisions dựa trên bằng chứng.

Ưu tiên kiểm chứng bằng prototype nhỏ hoặc integration tests thay vì chỉ suy luận lý thuyết.

## 9. Planning Documents

Tự xây dựng bộ tài liệu dự án. Nếu repository đã có quy trình hoặc AI development kit, hãy tuân theo quy trình đó thay vì tạo hệ thống tài liệu trùng lặp.

Cấu trúc tham khảo:

    docs/
    ├── product/
    │   ├── requirements.md
    │   ├── features.md
    │   └── user-flows.md
    ├── architecture/
    │   ├── architecture.md
    │   ├── data-model.md
    │   ├── security.md
    │   └── decisions.md
    ├── design/
    │   ├── design-system.md
    │   ├── wireframes.md
    │   └── ui-contracts.md
    ├── contracts/
    │   ├── api.md
    │   ├── htmx.md
    │   └── lifecycle.md
    ├── planning/
    │   ├── plan.md
    │   ├── tasks.md
    │   ├── progress.md
    │   └── risks.md
    └── testing/
        ├── test-strategy.md
        └── acceptance-tests.md

### plan.md

Phải bao gồm:

- Product scope.
- Architecture overview.
- Module boundaries.
- Feature inventory.
- MVP và các phiên bản tiếp theo.
- Implementation phases.
- Dependencies giữa features.
- Technical risks.
- Migration strategy.
- Testing strategy.
- Release criteria.

### decisions.md

Ghi lại các architecture decisions quan trọng:

- Context.
- Problem.
- Options considered.
- Decision.
- Rationale.
- Trade-offs.
- Consequences.
- Evidence hoặc test results.

### tasks.md

Chia toàn bộ plan thành các feature, epic và task có thể thực thi độc lập.

Mỗi task phải có:

- Task ID.
- Feature ID.
- Objective.
- Scope.
- Dependencies.
- Implementation requirements.
- API/UI contracts nếu liên quan.
- Acceptance criteria.
- Test requirements.
- Failure handling.
- Status.

Không tạo task quá lớn, mơ hồ hoặc không thể kiểm chứng.

Xây dựng dependency graph để xác định critical path và các task có thể thực hiện song song.

## 10. Feature-Driven Execution

Triển khai theo vertical slices thay vì xây toàn bộ backend rồi mới làm frontend.

Mỗi feature cần đi qua đầy đủ quy trình:

    Research
        → Feature specification
        → Architecture review
        → API/UI contracts
        → Implementation plan
        → Task breakdown
        → Implementation
        → Unit tests
        → Integration tests
        → UI tests
        → Review
        → Fix
        → Acceptance verification
        → Documentation
        → Complete

Mỗi feature hoàn thành phải có thể sử dụng được từ UI hoặc CLI nếu phù hợp.

Ví dụ Website Creation phải bao gồm:

- Form tạo website.
- Validation.
- Application service.
- Filesystem.
- Database provisioning.
- PHP-FPM pool.
- Nginx virtual host.
- WordPress installation.
- Job progress.
- Health check.
- Error handling.
- Rollback.
- End-to-end test.

Không đánh dấu feature hoàn thành nếu chỉ mới có UI mockup hoặc backend chưa tích hợp.

## 11. Git & Parallel Development

Nếu Git repository đã tồn tại, giữ nguyên các thay đổi hiện có của người dùng.

Sử dụng feature branches hoặc Git worktrees khi có lợi cho việc triển khai độc lập.

- Mỗi feature có phạm vi rõ ràng.
- Không để các agent sửa cùng một module hoặc contract đồng thời nếu chưa có coordination.
- Ưu tiên contract-first cho các feature phụ thuộc nhau.
- Commit theo logical changes.
- Review diff trước khi merge.
- Chạy regression tests trước và sau khi tích hợp.
- Không force push hoặc thực hiện destructive Git operations.
- Không merge code chưa đạt acceptance criteria.

Tự quyết định việc thực hiện tuần tự hay song song dựa trên dependency graph và rủi ro tích hợp.

## 12. Testing Requirements

Xây dựng test strategy bao gồm:

- Go unit tests.
- Integration tests với Docker thực tế.
- Configuration validation tests.
- Database migration tests.
- Filesystem permission tests.
- PHP-FPM pool isolation tests.
- Lifecycle tests.
- Concurrency tests.
- Failure injection tests.
- Backup/restore tests.
- Playwright end-to-end tests.
- UI/UX review.
- Regression tests.
- Resource usage benchmarks.

Các kịch bản bắt buộc kiểm chứng:

- Tạo nhiều website trên shared stack.
- Tạo đồng thời nhiều website.
- Đổi PHP version mà không mất dữ liệu.
- Restart shared service.
- Port đang bị chiếm dụng.
- Docker bị dừng đột ngột.
- Panel bị tắt giữa quá trình provisioning.
- Nginx configuration không hợp lệ.
- PHP-FPM configuration không hợp lệ.
- Database import thất bại.
- Permission denied.
- Source mount bị mất.
- Clear cache không ảnh hưởng website khác.
- Xóa website không làm mất repository bên ngoài.
- Restore từ backup.
- Recreate container không mất dữ liệu.
- Khởi động lại toàn bộ máy tính.

Chạy Playwright để kiểm tra các luồng người dùng thực tế. Tự đánh giá screenshot, phát hiện lỗi UI/UX và sửa trước khi đánh dấu hoàn thành.

Không giả lập kết quả test hoặc tuyên bố đã pass khi chưa chạy.

## 13. Definition of Done

Một task chỉ được hoàn thành khi:

- Implementation đáp ứng scope.
- Logic nghiệp vụ chính xác.
- UI và backend tích hợp đầy đủ.
- Không có lỗi nghiêm trọng đã biết.
- Validation và error handling đầy đủ.
- Security và data safety được kiểm tra.
- Tests liên quan đã chạy và đạt.
- Không phá vỡ tính năng hiện có.
- Documentation được cập nhật.
- Acceptance criteria được xác minh bằng bằng chứng.

Nếu chưa thể kiểm thử vì môi trường thiếu dependency hoặc quyền truy cập, phải ghi rõ blocker, không đánh dấu Done.

## 14. Autonomous Working Rules

- Chủ động lựa chọn giải pháp phù hợp nhất.
- Ưu tiên tính đơn giản, ổn định, dễ bảo trì và trải nghiệm developer.
- Không overengineering.
- Không tạo abstraction khi chưa có nhu cầu thực tế.
- Không bổ sung dependencies không cần thiết.
- Không triển khai feature ngoài scope nếu chưa có lý do rõ ràng.
- Không để mock data hoặc placeholder trong production feature.
- Không sửa test để che giấu lỗi implementation.
- Không bỏ qua lỗi vì muốn hoàn thành nhanh.
- Tự review và phản biện sau mỗi feature.
- Tự cập nhật plan, tasks, decisions và progress khi phát hiện vấn đề mới.
- Tự tiếp tục các task đã được xác định trong phạm vi dự án.
- Chỉ yêu cầu người dùng quyết định khi có vấn đề ảnh hưởng lớn đến dữ liệu, bảo mật, chi phí hoặc mục tiêu sản phẩm.
- Khi gặp blocker, thử giải quyết hoặc chuyển sang task độc lập khác và ghi nhận trạng thái.

## 15. Start Execution

Bắt đầu ngay theo thứ tự:

1. Inspect repository và môi trường phát triển.
2. Xác định trạng thái dự án hiện tại.
3. Nghiên cứu và phản biện toàn bộ yêu cầu.
4. Kiểm chứng các quyết định kiến trúc có rủi ro cao.
5. Hoàn thiện product requirements và architecture.
6. Thiết kế user flows, wireframes và design system.
7. Xây dựng feature inventory.
8. Tạo architecture decisions, API/UI contracts.
9. Tạo master plan và dependency graph.
10. Chia task theo từng feature.
11. Xác định MVP và thứ tự triển khai tối ưu.
12. Bắt đầu thực thi các task khả thi.
13. Kiểm thử, review, sửa lỗi và cập nhật tài liệu liên tục.

Không dừng lại ở việc viết một bản kế hoạch. Hãy sử dụng kế hoạch như nguồn điều phối quá trình phát triển và từng bước triển khai WooDev thành một sản phẩm thực tế, ổn định, có thể sử dụng hàng ngày.