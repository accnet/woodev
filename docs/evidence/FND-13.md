# Evidence — FND-13 (Platform Detection)

- **Task:** FND-13 · Platform detection
- **Agent:** Gemini
- **Ngày:** 2026-12-05

## Sản phẩm đã tạo

- [internal/platform/detect.go](../../internal/platform/detect.go): Nhận diện OS/arch, `/etc/os-release`, WSL1/WSL2 + networking mode (`nat`/`mirrored`), SELinux, systemd, Docker Engine + Compose CLI, workspace filesystem (`/proc/self/mountinfo` + `Statfs` + `fsutil.TestACLSupport`, chặn `9p`/`drvfs`), và port đang LISTEN (`/proc/net/tcp{,6}` + best-effort process qua `ss -ltnp` không cần `sudo`).
- [internal/platform/detect_test.go](../../internal/platform/detect_test.go): Unit tests với fixture `/etc/os-release`, `/proc/version`, `/proc/net/tcp`, `/proc/self/mountinfo`.
- [internal/platform/detect_integration_test.go](../../internal/platform/detect_integration_test.go): Integration test trên máy dev thật.

## Kết quả thực đo trên máy dev

```text
=== RUN   TestDetectOnRealDevHost
  DistroPretty: AlmaLinux 9.8 (Olive Jaguar), IsWSL: true, WSLVersion: 2, WSLNetworkMode: nat,
  SELinuxMode: disabled, SystemdActive: true, DockerReachable: true, DockerVersion: 29.9.1,
  ComposeVersion: v5.6.0, WorkspaceFS: {FSType: ext4, ACLSupport: true, IsDrvFS: false},
  ListeningPorts: [80: Busy=true, 3306: Busy=true, 8080: Busy=false, 8443: Busy=false]
--- PASS: TestDetectOnRealDevHost (0.09s)
```
