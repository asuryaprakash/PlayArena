# PlayArena — Build, Installer, Deployment & Operations Guide

**Version:** 1.0.0  
**Last Updated:** December 1, 2026

---

## 1. Prerequisites (Developer Build)

- **Go:** 1.16+ (`go.mod` specifies `go 1.16`, pure Go—no CGO or GCC compiler required; all Go modules are vendored in `vendor/` for offline/portable builds on any machine).
- **Windows Desktop UI Launcher:** Microsoft Edge or Google Chrome (automatically launched in `--app` mode when started with `-desktop`).
- **Optional:** Inno Setup 6 (`ISCC.exe`) if compiling the alternative script at [installer/PlayArena.iss](file:///c:/Users/salavala/OneDrive%20-%20RadiSys%20Corporation/Desktop/salavala/personal/PlayArena/installer/PlayArena.iss) — note that [scripts/build_installer.ps1](file:///c:/Users/salavala/OneDrive%20-%20RadiSys%20Corporation/Desktop/salavala/personal/PlayArena/scripts/build_installer.ps1) builds the self-contained GUI `PlayArena-Setup.exe` using pure Go with **zero external packaging tools**.

---

## 2. Running Automated Tests

Run all Go package unit and integration tests from the repository root:

```powershell
go test -count=1 -timeout 30s -v ./internal/... ./cmd/server
```

Packages covered:
- `playarena/internal/api` — E2E workflows, RBAC, dynamic facilities, multi-facility memberships, discounts, cash change, food menu + integrated walk-in ordering, audit archive/export/cleanup, email confirmations/invoices & Gmail auto-defaults.
- `playarena/internal/exporter` — SMTP normalization, `AUTH LOGIN` mock protocol flow, Gmail `535` error reporting, zipped OpenXML workbook export.
- `playarena/internal/store` — QR scan validation rules, occupancy limits, waiver & pool water chemistry safety thresholds.

---

## 3. Building Desktop Binary & Windows Installables

Run the unified build script:

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File scripts/build_installer.ps1
```

### What `build_installer.ps1` Executes
1. Runs `go test -count=1 -timeout 30s ./internal/... ./cmd/server`.
2. Generates `installer/assets/playarena.ico` via [cmd/genicon/main.go](file:///c:/Users/salavala/OneDrive%20-%20RadiSys%20Corporation/Desktop/salavala/personal/PlayArena/cmd/genicon/main.go).
3. Builds:
   - `playarena.exe` (console binary in project root + copied as `playarena-cli.exe` into payload)
   - `cmd/installer/payload/PlayArena.exe` (`-ldflags="-H windowsgui"` windowless GUI binary for shortcuts)
4. Compiles the standalone self-extracting installer **`dist/PlayArena-Setup.exe`** (`cmd/installer`, `-ldflags="-H windowsgui"`).
5. Zips portable files into **`dist/PlayArena-Portable-Windows.zip`** (`dist/portable/PlayArena/`).

---

## 4. Installing & Uninstalling on Windows

### Standard GUI Install
1. Run `dist/PlayArena-Setup.exe`.
2. Confirm the prompt showing:
   - **Install Directory:** `%LOCALAPPDATA%\Programs\PlayArena`
   - **Database & Logs Directory:** `%LOCALAPPDATA%\PlayArena` (`playarena.db`, `playarena.log`)
3. Setup stops any running `PlayArena.exe` / `playarena.exe` processes, copies binaries and `playarena.ico`, creates:
   - Desktop shortcut (`PlayArena.lnk`)
   - Start Menu shortcuts (`PlayArena Desktop`, `PlayArena LAN & Mobile Server`, `PlayArena Data Folder`, `Uninstall PlayArena`)
   - Windows Add/Remove Programs registry entry (`HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\PlayArena`).

### Installer CLI Flags
`PlayArena-Setup.exe` supports automated rollout flags (defined in [cmd/installer/main.go](file:///c:/Users/salavala/OneDrive%20-%20RadiSys%20Corporation/Desktop/salavala/personal/PlayArena/cmd/installer/main.go#L244-L248)):

```powershell
# Silent installation to default or custom folder
.\dist\PlayArena-Setup.exe -silent
.\dist\PlayArena-Setup.exe -silent -dir "D:\Apps\PlayArena"

# Uninstall (Start Menu shortcut or CLI; preserves %LOCALAPPDATA%\PlayArena database safely)
Uninstall-PlayArena.exe -uninstall
Uninstall-PlayArena.exe -uninstall -silent
```

---

## 5. Runtime Flags, Database Resolution & Environment Variables

### Server CLI Flags (`cmd/server/main.go`)
| Flag | Default | Description |
| :--- | :--- | :--- |
| `-desktop` | `false` | Launches Edge/Chrome `--app=http://localhost:<port>` desktop window (attaches to existing healthy instance if already listening). |
| `-addr` | `:8080` (or `PLAYARENA_ADDR`) | HTTP listen address (`<ip>:<port>` or `:<port>`). |
| `-dsn` | Auto-resolved (or `PLAYARENA_DSN`) | SQLite database file path. |

### Database Path Resolution Order (`resolveDefaultDSN`)
1. Explicit `-dsn` flag or `PLAYARENA_DSN` environment variable.
2. `playarena.db` in current working directory **if it already exists** (preserves portable USB/folder mode).
3. `%LOCALAPPDATA%\PlayArena\playarena.db` (default for installed Windows desktop shortcuts).

### Environment Variables
| Variable | Default | Purpose |
| :--- | :--- | :--- |
| `PLAYARENA_ADDR` | `:8080` | HTTP bind address. |
| `PLAYARENA_DSN` | Auto-resolved | SQLite path. |
| `PLAYARENA_JWT_SECRET` | `playarena-local-dev-secret-change-in-cloud` | HMAC-SHA256 signing key (set a strong secret in production/cloud). |
| `PLAYARENA_DB_DRIVER` | `sqlite` | Persistence driver identifier. |

---

## 6. Gmail / SMTP Setup & Troubleshooting

1. Open **Admin → Email Delivery & Periodic Audit**.
2. Click **Gmail (587)** (or **Outlook / M365 (587)** / **Zoho (587)**), or type a `@gmail.com` address in **SMTP Username** to auto-fill `smtp.gmail.com:587` and `From Email`.
3. For Gmail accounts:
   - Enable **2-Step Verification** on the Google Account.
   - Generate a **16-character Google App Password** (`myaccount.google.com/apppasswords`).
   - Paste it into **SMTP Password** (spaces in `xxxx xxxx xxxx xxxx` are stripped automatically).
4. Click **✉️ Send Test Email** to validate immediately, then **Save Email Settings**.
5. Check **Audit History** (`email_failed`) or `%LOCALAPPDATA%\PlayArena\playarena.log` (or `playarena.log` alongside portable `playarena.db`) for exact SMTP diagnostics if delivery fails.

---

## 7. LAN Mobile Access & Cloud Docker Deployment

### Local Network Access (Phone / Tablet)
- On startup, PlayArena prints non-loopback LAN URLs:
  - Member Pass Portal: `http://<LAN-IP>:8080/mobile`
  - Staff Gate Scanner: `http://<LAN-IP>:8080/scanner`
- **Camera Note:** Modern mobile browsers restrict `getUserMedia` camera access to `https://` or `localhost`. For camera QR scanning on phones over LAN/internet, place PlayArena behind an HTTPS reverse proxy (Caddy, Nginx, or Cloudflare Tunnel); USB scanners and manual token entry work over plain HTTP on LAN.

### Docker / Cloud Container (`Dockerfile`)
```powershell
docker build -t playarena:latest .
docker run -d -p 8080:8080 `
  -e PLAYARENA_JWT_SECRET="replace-with-random-secret" `
  -e PLAYARENA_DSN="/data/playarena.db" `
  playarena:latest
```

To migrate to PostgreSQL, implement `store.Store` (`internal/store/store.go`) backed by PostgreSQL using [migrations/postgres/001_init.sql](file:///c:/Users/salavala/OneDrive%20-%20RadiSys%20Corporation/Desktop/salavala/personal/PlayArena/migrations/postgres/001_init.sql).
