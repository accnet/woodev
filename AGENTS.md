# WooDev — Agent Operating Guide

File này là luật làm việc chung cho mọi coding agent (Codex, Gemini, Claude…) trong repo. Đọc toàn bộ trước khi làm bất cứ việc gì. Nếu file này mâu thuẫn với yêu cầu gốc, yêu cầu gốc thắng; nếu mâu thuẫn với chỉ dẫn trực tiếp của người dùng trong phiên, người dùng thắng.

## 1. Nguồn sự thật (đọc theo thứ tự)

1. `plan.md` — yêu cầu sản phẩm gốc (không sửa file này).
2. `docs/planning/plan.md` — master plan, phase, MVP, release criteria.
3. `docs/architecture/decisions.md` — ADR. Không triển khai ngược ADR Accepted; ADR Proposed chỉ được coi là chắc chắn sau khi spike tương ứng cập nhật Evidence.
4. `docs/planning/tasks.md` — task, dependency, AC, test requirements, status.
5. `docs/planning/progress.md` — trạng thái hiện tại, open questions, handoffs, nhật ký.
6. `docs/planning/risks.md`.
7. Các docs khác trong `docs/` khi đã được tạo (contracts, design, testing).

## 2. Quyết định đã chốt với người dùng (2026-12-05)

Chi tiết trong `progress.md` → "Quyết định của người dùng". Không tự thay đổi các quyết định này.

- Web port: **8080 / 8443** mặc định. Máy dev có nginx host chiếm 80, MariaDB host chiếm 3306 — WooDev chạy song song, không đụng tới chúng.
- Domain suffix: **`.localhost`** mặc định (zero-config); **`.test`** là tùy chọn có hosts helper. Lưu ý kỹ thuật: request nội bộ từ PHP tới `*.localhost` có thể bị libcurl ép về 127.0.0.1 — xem ADR-009 và SPK-05.
- Ownership: **ADR-004 (UID site trong container + POSIX default ACL)**. Nếu SPK-01 thất bại: **dừng, ghi kết quả, hỏi người dùng** — không tự chuyển sang `shared-uid`.
- Merge: agent tự merge `--ff-only` khi task đạt DoD; review chéo cuối mỗi phase (prompt trong `docs/agents/prompts.md` §4).

## 3. Phân công

Hai agent chạy song song theo lane trong `tasks.md` §2. Một task chỉ do **một** agent sở hữu.

| Phase | Codex (backend/core/infra) | Gemini (UI/docs/research) |
|---|---|---|
| P0 | ENV-01 (**làm đầu tiên, trước mọi việc khác**), SPK-01, 02, 03, 07, 08, 09, 10, 11 | DOC-01, DOC-03, SPK-04, SPK-05, SPK-06, sau đó DOC-02, DOC-04 (khi spike liên quan đã có kết quả) |
| P1 | FND-01 (**gating**), 02, 03, 04, 05, 06, 07, 08, 12, 13 | FND-09, FND-10, FND-11 (sau khi FND-01, 02 merge; FND-11 cần FND-06) |
| P2 | STK-01, 02, 03, ONB-01, 02, 03, 05, 06 | ONB-04, STK-04, SET-01 |
| P3 | SITE-01, 02, 03, 07, 08, 10, FS-01, RT-01, 02, 03, WEB-01, 02, DNS-01, DB-01, WP-01, 02, MAIL-01 | SITE-04, 05, 06, 09, E2E-01 |
| P4 | LOG-01, TERM-01, CLI-01, REL-01 | LOG-02, LOG-03, TERM-02, REL-02 |
| P5+ | Phân công lại khi P4 xong (ghi vào bảng này) | |

Khi hết task khả thi trong lane của mình: chọn task tiếp theo **chưa có ai claim** mà mọi dependency đã `Done`, ưu tiên task trên critical path. Không lấy task của lane kia nếu agent đó chưa xác nhận nhường trong `progress.md` → Handoffs.

### Quyền sở hữu file (tránh sửa chồng)

| Vùng | Chủ sở hữu | Agent kia muốn sửa thì |
|---|---|---|
| `internal/store/migrations/`, `internal/jobs/`, `internal/docker/`, `internal/stack/`, `internal/runtime/`, `internal/site/` | Codex | Ghi yêu cầu vào Handoffs |
| `web/` (templ, css, assets), `internal/web/views/`, `internal/web/components/`, `docs/design/`, `e2e/` | Gemini | Ghi yêu cầu vào Handoffs |
| `docs/contracts/*` | Tác giả task [contract] | Đề xuất thay đổi qua Handoffs; chủ sở hữu sửa |
| `docs/planning/tasks.md`, `progress.md` | Chung | Chỉ sửa dòng Status của task mình và **thêm** dòng vào log/handoffs; không viết lại đoạn của người khác |
| `AGENTS.md`, `docs/planning/plan.md`, `decisions.md` | Chung | Thay đổi phải có lý do ghi trong progress log |

## 4. Quy trình cho mỗi task

1. **Chọn & claim:** kiểm tra dependency đều `Done`. Trong checkout chính (`/home/accnet/woodev`, nhánh `main`), sửa Status → `In progress (codex|gemini)`, commit `chore(tasks): claim <TASK-ID>`. Nếu thấy task đã bị claim → chọn task khác.
2. **Worktree:** `git worktree add ../woodev-<agent>-<task-id> -b feat/<task-id>-<slug> main`. Làm việc trong worktree đó, không làm trong checkout chính.
3. **Research:** đọc AC, contracts, ADR liên quan; đọc tài liệu chính thức khi đụng tới Docker/PHP-FPM/Nginx/MariaDB/Redis/WordPress/HTMX/Tailwind. Không đoán API.
4. **Contract trước:** nếu task là [contract] hoặc tạo interface agent kia sẽ dùng, viết/cập nhật contract doc trước rồi mới code.
5. **Implement** theo §6. Giữ phạm vi đúng task; phát hiện việc ngoài phạm vi → ghi thành task mới đề xuất trong progress log.
6. **Test** theo Test requirements của task + DoD chung. Chạy thật.
7. **Evidence:** tạo `docs/evidence/<TASK-ID>.md`: lệnh đã chạy, kết quả (tóm tắt + đoạn output quan trọng), screenshot path nếu UI, những gì **chưa** kiểm chứng được và vì sao.
8. **Docs:** cập nhật contracts/ADR/risks bị ảnh hưởng.
9. **Self-review:** đọc lại toàn bộ diff (`git diff main...`), kiểm tra checklist §6 và §7.
10. **Merge:** `git rebase main` → chạy lại test → `git -C /home/accnet/woodev merge --ff-only feat/<task-id>-<slug>`. Nếu ff-only thất bại thì rebase lại, không dùng merge commit ép buộc.
11. **Đóng task:** Status → `Done` (hoặc `Blocked(<lý do>)`), thêm dòng vào bảng Nhật ký của `progress.md`, xóa worktree (`git worktree remove`), commit trên main.

Một task chỉ `Done` khi thỏa DoD chung (tasks.md §0) + toàn bộ AC, có evidence. Nếu môi trường thiếu dependency/quyền → `Blocked(...)`, không bao giờ `Done`.

## 5. Git

- Repo chưa khởi tạo → ENV-01 (Codex) chạy `git init -b main`, `.gitignore` (bin/, test-results/, node_modules/, `*.db`, workspace test, secrets), commit đầu gồm `plan.md`, `AGENTS.md`, `GEMINI.md`, `docs/`. Gemini chờ commit này xuất hiện rồi mới bắt đầu.
- Commit theo thay đổi logic, message dạng `feat(site): ... [SITE-03]`, `fix(...)`, `test(...)`, `docs(...)`, `spike(...)`; kết thúc bằng dòng attribution nếu công cụ của bạn yêu cầu.
- Cấm: `push --force`, `reset --hard` trên nhánh người khác, `rebase` nhánh `main`, `git clean -fdx` trong checkout chính, xóa nhánh chưa merge của agent khác, sửa lịch sử đã merge.
- Không commit secrets, DB file, workspace test, binary.

## 6. Quy tắc kỹ thuật (bắt buộc)

- Stack: Go (pin trong `go.mod`), templ, HTMX, Tailwind v4 standalone, SQLite (`modernc.org/sqlite`), Docker Engine API + Compose CLI, SSE, WebSocket + xterm.js, Lucide sprite, `go:embed`. **Không** React/SPA/Node runtime/microservice. Thêm dependency mới phải ghi lý do trong ADR hoặc evidence.
- Module boundary theo `docs/planning/plan.md` §4.1. Handler không gọi Docker trực tiếp; chỉ gọi application service.
- **Không shell interpolation** với dữ liệu người dùng: `exec.Command(name, args...)`, Docker exec với `[]string`.
- Mọi thao tác có tác dụng phụ đi qua Job Engine: step idempotent + Undo, lock theo thứ tự `stack → runtime → site`.
- Config sinh ra: render → staging → validate (`nginx -t`, `php-fpm -t`, `docker compose config`) → swap atomic → reload → probe → rollback.
- Filesystem: chỉ dùng `fsutil.SafeJoin/AtomicWrite/SafeRemoveAll`; không `os.RemoveAll` trực tiếp ngoài fsutil; không follow symlink khi xóa; không `chmod 777`; chỉ mount thư mục, không mount file đơn.
- Lỗi: typed errors, context cancellation, timeouts, `slog` structured log có `op`, `site`, `job_id`.
- UI: dùng component chung trong `internal/web/components`; không duplicate; đủ state loading/empty/error/disabled/success; destructive action phải có ConfirmDestructive; job dài hiển thị progress không block UI; impact analysis trước khi đụng shared service.
- Không mock data/placeholder trong production path; tab/tính năng chưa có thì hiển thị trạng thái "chưa khả dụng" thật, không dữ liệu giả.
- Không overengineering: không abstraction chưa có nhu cầu thứ hai.

## 7. An toàn môi trường máy dev (bắt buộc)

Máy dev là máy thật của người dùng (WSL2 AlmaLinux 9.8, Docker 29.9.1, Compose v5.6.0).

- **Không đụng** container/network/volume không có label `dev.woodev.managed=true`; đặc biệt `saas-*` (đang chạy) và `fulfillment-core-*`.
- **Không dừng/sửa** nginx, MariaDB, php-fpm đang chạy trực tiếp trên host.
- Test Docker dùng compose project `woodev-test-<agent>-<rand>`, port ngẫu nhiên trống, workspace tạm trong `/tmp` hoặc thư mục test; cleanup chỉ theo label + project của chính test đó. Không bao giờ dùng project `woodev` (dành cho bản chạy thật của người dùng).
- **Cấm:** `docker system prune`, `docker volume prune`, `docker image prune -a`, xóa image/volume không do chính test tạo.
- **Không sudo.** Không sửa `/etc/hosts`, Windows hosts, trust store Linux/Windows, systemd system units, cấu hình Docker daemon. Khi spike/task cần các việc này: viết script + hướng dẫn, ghi vào progress → "Needs human" và dừng phần đó (làm tiếp phần khác).
- Không chạy `wsl --shutdown`/reboot. Kịch bản reboot là manual checklist cho người dùng.
- Cài tool chỉ vào `~/.local/` hoặc thư mục dự án; kiểm checksum khi tải binary.
- Không gửi thông tin cá nhân/đường dẫn người dùng tới dịch vụ ngoài.

## 8. Testing & trung thực

- Không bao giờ tuyên bố test pass khi chưa chạy; không sửa test để che lỗi; không skip test mà không ghi lý do trong evidence.
- Lệnh chuẩn (sau FND-01): `make test`, `make test-integration`, `make e2e`, `make lint`. Trước khi merge: tối thiểu `make lint test` + test tích hợp/E2E mà task yêu cầu.
- UI task: chạy Playwright, xem screenshot (light + dark), tự sửa lỗi hiển thị trước khi `Done`.
- Spike: code trong `spikes/<SPK-ID>/`, kết quả ghi vào ADR (mục Evidence) + `docs/evidence/<SPK-ID>.md`; số liệu thật, ghi rõ môi trường.

## 9. Phối hợp giữa các agent

- Cần thứ gì từ agent kia (contract, API, component, migration) → thêm dòng vào `progress.md` → **Handoffs**: `| ngày | từ → đến | task | yêu cầu | trạng thái |`. Trong lúc chờ, làm task khác không phụ thuộc.
- Đầu mỗi phiên: `git -C /home/accnet/woodev log --oneline -20`, đọc Handoffs và Status để biết agent kia vừa làm gì.
- Phát hiện vấn đề kiến trúc → cập nhật ADR (Proposed) + risks, ghi progress log; nếu ảnh hưởng task của agent kia thì thêm Handoff.

## 10. Khi nào dừng và hỏi người dùng

Chỉ khi: có nguy cơ mất dữ liệu người dùng; cần sudo/quyền admin Windows; thay đổi quyết định đã chốt trong yêu cầu gốc (§3 của `plan.md`); thêm chi phí/dịch vụ ngoài; mâu thuẫn không tự giải quyết được giữa AC và thực tế. Mọi trường hợp khác: tự quyết, ghi lý do.

## 11. Checklist phiên làm việc

**Bắt đầu:** đọc §1 → `git log` + Status + Handoffs → chọn task theo §3 → claim.
**Kết thúc:** task đang dở phải ở trạng thái commit được trên nhánh feature (WIP commit OK) + dòng progress log ghi rõ đã làm gì, còn gì, bước tiếp theo. Không để worktree có thay đổi chưa commit mà không ghi chú.
