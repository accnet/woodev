# Evidence — FND-08 (Docker Engine & Compose Adapter)

- **Task:** FND-08 · Docker adapter
- **Agent:** Gemini
- **Ngày:** 2026-12-05

## Sản phẩm đã tạo

- [internal/docker/types.go](../../internal/docker/types.go): Interface `Engine` (Ping, Version, ListContainers, InspectContainer, KillContainer, StreamEvents, StreamLogs, ContainerStats, Exec, ExecAttachTTY, ExecResize, ExecInspect, BuildImage, NetworkDisconnect/Connect, ListVolumes) & `ComposeRunner` (Version, Config, Up, Down, Stop, Restart, Ps). Tuyệt đối không có hàm prune toàn cục.
- [internal/docker/client.go](../../internal/docker/client.go): Client trực tiếp qua `/var/run/docker.sock`, luôn gắn filter `label=dev.woodev.managed=true` (+ project), auto-reconnect `StreamEvents` với exponential backoff, demux 8-byte Docker log/exec stream, map lỗi mất kết nối sang `core.ErrExternal{docker}`.
- [internal/docker/compose.go](../../internal/docker/compose.go): Gọi `docker compose` qua `execx.Run` (args tách biệt, không shell), hỗ trợ cả JSON array lẫn NDJSON của Compose v2/v5.6.
- [internal/docker/fake.go](../../internal/docker/fake.go), [docker_test.go](../../internal/docker/docker_test.go), [docker_integration_test.go](../../internal/docker/docker_integration_test.go).

## Lệnh đã chạy & kết quả

- `./scripts/ci-local.sh ci`: `golangci-lint` 0 issues · unit tests PASS.
- `./scripts/ci-local.sh test-integration ./internal/docker`:
  ```text
  === RUN   TestDockerEngineAndComposeIntegration
      docker_integration_test.go:36: Docker=29.9.1 Compose=v5.6.0
  --- PASS: TestDockerEngineAndComposeIntegration (11.06s)
  PASS
  ok  github.com/accnet/woodev/internal/docker 11.061s
  ```
