# Evidence — SPK-09 (Terminal WebSocket ↔ Docker Engine API Exec TTY)

- **Task:** SPK-09 · Terminal WebSocket ↔ docker exec
- **Agent:** Gemini
- **Ngày:** 2026-12-05
- **Môi trường:** WSL2 AlmaLinux 9.8, Docker Engine 29.9.1, Go 1.27.4, image `woodev-test-gemini/php:8.3-spk08` + `mariadb:11.4`, WordPress thật, project `woodev-test-gemini-spk09`.

## Lệnh đã chạy

```bash
./spikes/SPK-09/run.sh
```

## Kết quả kiểm thử

| Kịch bản | Kết quả | Chi tiết đo được |
|---|---|---|
| Engine API exec create + hijack `/exec/{id}/start` (`HTTP 101`) | **PASS** | Kết nối TTY trực tiếp qua `/var/run/docker.sock` bằng Go thuần. |
| Prompt khi UID không có trong `/etc/passwd` | **PASS** | Truyền `PS1=woodev@<slug>:\w$ ` + `HOME=/srv/sites/<slug>/tmp` + `bash --norc --noprofile -i` cho prompt sạch `woodev@site1:/srv/sites/site1/public$`, không bị `I have no name!`. |
| **Phát hiện bảo mật quan trọng về `User` trong Docker exec** | **CRITICAL FINDING** | Truyền `User: "20001"` (thiếu GID) khiến Docker đặt `uid=20001 gid=0(root) groups=0(root)`! Do đó `TERM-01`, `WP-01`, `CLI-01` **bắt buộc** luôn truyền dạng `"<uid>:<uid>"` (ví dụ `"20001:20001"`). |
| Resize TTY (`/exec/{id}/resize?h=40&w=120`) | **PASS** | `stty size` trong phiên xác nhận `40 120`. |
| Ctrl-C (`\x03`) ngắt tiến trình đang chạy (`sleep 30`) | **PASS** | Trở về prompt trong **201 ms**. |
| Chạy tương tác `wp plugin list` dưới UID site (không `--allow-root`) | **PASS** | Trả đầy đủ bảng plugin WordPress (`akismet`, `hello`). |
| Đóng tab & chống rò rỉ exec process | **PASS** | Khi WebSocket đóng, gửi `\x03` → `exit\n` → đóng kết nối TCP (kèm kiểm tra `/exec/{id}/json` dự phòng trong `TERM-01`): `Running=false`, `leaked_bash_processes=0`. |

## Chưa kiểm chứng

- Cầu nối WebSocket đầy đủ từ trình duyệt (`xterm.js` ↔ `coder/websocket`) sẽ được kiểm chứng trong integration & Playwright E2E của `TERM-01` và `TERM-02` (P4).
