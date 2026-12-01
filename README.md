# PlayArena — Swimming Pool & Kids Play Area Management Software

PlayArena is a unified facility management platform for **Swimming Pools**, **Kids Play Areas**, and multi-activity family entertainment centers. It builds into a **self-contained Windows Desktop application & standalone Installer** (backed by local WAL-mode SQLite) while exposing a **cloud-ready REST API** and **mobile web/PWA views** for members and roaming gate staff.

## Documentation Suite
- [Software Requirements Specification (SRS)](docs/REQUIREMENTS.md) — Personas, RBAC matrix, functional & non-functional requirements (`FR-1`..`FR-11`, `NFR-1`..`NFR-6`), test traceability.
- [Architecture & Feature Design](docs/FEATURE_DESIGN.md) — System & ER diagrams, package map, multi-facility membership logic, food/cash/audit/SMTP feature designs.
- [REST API Reference](docs/API_REFERENCE.md) — Complete endpoint, role-guard, and payload reference for `/api/v1/*`.
- [Build, Installer & Operations Guide](docs/DEPLOYMENT_AND_OPERATIONS.md) — Automated tests, building `PlayArena-Setup.exe` & portable ZIP, silent install/uninstall, Gmail SMTP setup, Docker.
- [Staff & Administrator User Guide](docs/USER_GUIDE.md) — Step-by-step daily instructions for Admin, Front Desk, Maintenance, and Gate Staff.

## Key Capabilities
- **Strict Role-Based Access Control (RBAC)**: Scoped UI tabs and API authorization for `admin`, `front_desk`, `maintenance`, `lifeguard`, and `play_attendant`.
- **Dynamic Facilities & Multi-Facility Memberships**: Add/edit/close/delete facilities (`open`, `maintenance`, `closed`). Memberships link to one or more facilities and automatically disable if a linked facility closes or is removed; closed facilities are excluded from Walk-In admissions.
- **Walk-In Billing + Integrated Popcorn, Snacks & Cool Drinks**: Admit groups with dynamic kids lists, discounts, cash tendered & change calculation, and optional Popcorn/Snacks/Cool Drinks ordered right inside Walk-In billing—plus a dedicated **🍿 Food & Snacks** menu & counter-order tab.
- **Member Registration & Family QR Passes**: Store adult/child profiles, photo/Aadhaar safety documents, liability waivers, and scannable `PA-...` QR passes (`/api/v1/passes/qr.png`, `/mobile`).
- **Dual-Mode QR Gate Access Control (`/scanner` & Desktop Scanner)**: USB keyboard-wedge + offline camera (`BarcodeDetector` & bundled `jsQR`) validation checking active status, validity dates, remaining visits, waiver, facility access, and live capacity.
- **Pool Chemistry & Employee Maintenance**: Chlorine ppm, pH, and temperature logging with automatic `ok` / `attention` / `critical` alerts and task queues.
- **Financial Audit & Vouchers**: Daily / Weekly / Monthly / Yearly revenue breakdowns (Walk-In, Membership, Food), employee salary & expense vouchers (`VCH-...`), net profit tracking, and CSV export.
- **1-Month Audit Retention, Zipped Excel Export & Email Notifications**: Automatic hourly archival of logs older than 1 month, OpenXML `.xlsx` + `.zip` export, export-guarded archive cleanup, periodic zipped audit emails, and Gmail/Outlook/Zoho SMTP confirmations & invoices (with Center Email in Center Profile).

## Quick Start (Windows Desktop)
1. Install with **`dist/PlayArena-Setup.exe`** (built via `scripts/build_installer.ps1`), double-click **`PlayArena-Desktop.bat`**, or run from source:
   ```powershell
   go build -o playarena.exe ./cmd/server
   .\playarena.exe -desktop
   ```
2. Sign in with any pre-seeded demo account:
   - **Admin**: `admin` / `admin123`
   - **Front Desk**: `desk` / `desk123`
   - **Maintenance**: `maint` / `maint123`
   - **Lifeguard**: `lifeguard` / `guard123`

## Mobile Access (LAN & Cloud)
- On startup, PlayArena prints your PC's LAN IP URLs (e.g., `http://192.168.x.x:8080/mobile` and `/scanner`).
- Note: Mobile browsers require **HTTPS** (or `localhost`) for camera access (`getUserMedia`). When running behind a reverse proxy (Caddy/Nginx/Cloudflare) over HTTPS, phone camera scanning works automatically; on local HTTP, USB scanners and manual entry work everywhere.

## Build Windows Installer & Run Tests
All Go dependencies are vendored in `vendor/` and frontend scanner dependencies (`jsQR.min.js`) are bundled in `web/static/vendor/`, so the repository builds cleanly on any machine without internet access.

```powershell
# Run full automated test suite (offline-safe via vendor/)
go test -mod=vendor -count=1 -timeout 30s ./...

# Test, compile binaries, and build dist/PlayArena-Setup.exe + dist/PlayArena-Portable-Windows.zip
powershell -NoProfile -ExecutionPolicy Bypass -File scripts/build_installer.ps1
```
