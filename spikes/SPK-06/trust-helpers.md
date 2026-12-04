# Trust Store Helpers (SPK-06 — ADR-014)

Các lệnh sau **không bao giờ được WooDev tự chạy ngầm**; WooDev chỉ sinh lệnh đúng theo OS/distro để người dùng tự xác nhận.

## 1. Windows (từ WSL2 — cho Chrome & Edge trên Windows)

Chạy từ terminal WSL (không cần UAC admin vì cài vào CurrentUser Root, nhưng Windows sẽ bật hộp thoại xác nhận):
```bash
certutil.exe -user -addstore Root "$(wslpath -w ~/WooDev/state/ca/ca.crt)"
```
Gỡ bỏ:
```bash
certutil.exe -user -delstore Root "WooDev Local Root CA"
```

## 2. Linux — AlmaLinux / RHEL / Fedora (cần `sudo`)
```bash
sudo cp ~/WooDev/state/ca/ca.crt /etc/pki/ca-trust/source/anchors/woodev-local-ca.crt
sudo update-ca-trust extract
```

## 3. Linux — Ubuntu / Debian (cần `sudo`)
```bash
sudo cp ~/WooDev/state/ca/ca.crt /usr/local/share/ca-certificates/woodev-local-ca.crt
sudo update-ca-certificates
```

## 4. Firefox (dùng NSS trust store riêng)
- Trên Windows: bật `security.enterprise_roots.enabled = true` trong `about:config` (tự nhận Windows Root store), **hoặc** vào *Settings → Privacy & Security → Certificates → View Certificates → Authorities → Import* chọn `ca.crt`.
- Trên Linux: Import `ca.crt` trong *Authorities* hoặc dùng `certutil` (gói `nss-tools`).
