# PlayArena — Architecture & Feature Design

**Version:** 1.0.0  
**Last Updated:** December 1, 2026

---

## 1. High-Level System Architecture

PlayArena compiles into a single Go executable that embeds all static UI assets (`web/embed.go`) and SQLite schema migrations (`migrations/embed.go`).

```mermaid
flowchart TB
    Desktop["Desktop Window (Edge/Chrome --app)"] --> API["HTTP Router & Middleware (internal/api)"]
    MobilePass["Member PWA (/mobile)"] --> API
    MobileScanner["Staff Gate Scanner (/scanner)"] --> API

    subgraph CoreServer["PlayArena Server (cmd/server)"]
        API --> Auth["JWT & Scrypt Auth (internal/auth)"]
        API --> Exporter["OpenXML .xlsx/.zip & SMTP (internal/exporter)"]
        API --> Worker["Hourly Audit Archive & Mail Worker"]
        API --> StoreIface["store.Store Interface (internal/store/store.go)"]
        Worker --> StoreIface
        Worker --> Exporter
    end

    StoreIface --> SQLite["SQLiteStore WAL DB (internal/store/sqlite.go)"]
    SQLite --> DBFile[("playarena.db")]
    StoreIface -. "Future Cloud Adapter" .-> PG[("PostgreSQL (migrations/postgres/001_init.sql)")]
    Exporter --> SMTP["External SMTP Server (Gmail / M365 / Zoho)"]
```

### Repository Package Layout

| Path | Responsibility |
| :--- | :--- |
| [cmd/server/main.go](file:///c:/Users/salavala/OneDrive%20-%20RadiSys%20Corporation/Desktop/salavala/personal/PlayArena/cmd/server/main.go) | Entrypoint, CLI flags (`-desktop`, `-addr`, `-dsn`), DB path resolution (`%LOCALAPPDATA%\PlayArena\playarena.db` or working-dir `playarena.db`), log teeing (`playarena.log`), background worker startup, and Edge/Chrome `--app` launcher. |
| [cmd/installer/main.go](file:///c:/Users/salavala/OneDrive%20-%20RadiSys%20Corporation/Desktop/salavala/personal/PlayArena/cmd/installer/main.go) | Standalone GUI Windows Installer & Uninstaller embedding `payload/*` (`PlayArena.exe`, `playarena-cli.exe`, `playarena.ico`, `README.md`). |
| [cmd/genicon/main.go](file:///c:/Users/salavala/OneDrive%20-%20RadiSys%20Corporation/Desktop/salavala/personal/PlayArena/cmd/genicon/main.go) | Pure-Go `.ico` icon generator producing `installer/assets/playarena.ico`. |
| [internal/models/models.go](file:///c:/Users/salavala/OneDrive%20-%20RadiSys%20Corporation/Desktop/salavala/personal/PlayArena/internal/models/models.go) | Domain structs, JSON contracts, and `ArenaSettings.ApplySMTPProviderDefaults()`. |
| [internal/auth/auth.go](file:///c:/Users/salavala/OneDrive%20-%20RadiSys%20Corporation/Desktop/salavala/personal/PlayArena/internal/auth/auth.go) | Prefixed random IDs, salted `scrypt` password hashing, HS256 JWT signing/verification, and QR token formatting. |
| [internal/store/store.go](file:///c:/Users/salavala/OneDrive%20-%20RadiSys%20Corporation/Desktop/salavala/personal/PlayArena/internal/store/store.go) | Backend-agnostic `Store` interface decoupling business handlers from SQLite/PostgreSQL. |
| [internal/store/sqlite.go](file:///c:/Users/salavala/OneDrive%20-%20RadiSys%20Corporation/Desktop/salavala/personal/PlayArena/internal/store/sqlite.go) | Complete SQLite persistence, auto-migrations, business rule enforcement, finance aggregation, and audit lifecycle. |
| [internal/api/server.go](file:///c:/Users/salavala/OneDrive%20-%20RadiSys%20Corporation/Desktop/salavala/personal/PlayArena/internal/api/server.go) | REST handlers, RBAC middleware, QR PNG generator, email HTML template builders, and hourly maintenance ticker. |
| [internal/exporter/audit_zip_xlsx.go](file:///c:/Users/salavala/OneDrive%20-%20RadiSys%20Corporation/Desktop/salavala/personal/PlayArena/internal/exporter/audit_zip_xlsx.go) | Pure-Go OpenXML `.xlsx` + `.zip` generator and resilient SMTP client (`PLAIN` + `AUTH LOGIN`, TLS/STARTTLS, Gmail/M365 handling). |
| [web/](file:///c:/Users/salavala/OneDrive%20-%20RadiSys%20Corporation/Desktop/salavala/personal/PlayArena/web) | Embedded SPA (`index.html`, `app.js`, `app.css`), `/mobile`, `/scanner`, `manifest.json`, and offline `vendor/jsQR.min.js`. |

---

## 2. Database Schema & Entity Relationships

PlayArena uses 17 SQLite tables defined in [migrations/sqlite/001_init.sql](file:///c:/Users/salavala/OneDrive%20-%20RadiSys%20Corporation/Desktop/salavala/personal/PlayArena/migrations/sqlite/001_init.sql) with backwards-compatible schema evolution in `SQLiteStore.Migrate()`.

```mermaid
erDiagram
    EMPLOYEES ||--o{ MAINTENANCE_TASKS : assigned_to
    EMPLOYEES ||--o{ MAINTENANCE_LOGS : logged_by
    EMPLOYEES ||--o{ EXPENSES : salary_for

    ZONES ||--o{ ACTIVE_OCCUPANCY : holds
    ZONES ||--o{ MAINTENANCE_LOGS : inspected_in

    CUSTOMERS ||--o{ CUSTOMERS : guardian_of
    CUSTOMERS ||--o{ MEMBERSHIPS : owns
    CUSTOMERS ||--o{ ACTIVE_OCCUPANCY : checked_in

    MEMBERSHIP_PLANS ||--o{ MEMBERSHIPS : defines
    MEMBERSHIPS ||--o{ ACCESS_LOGS : scanned_with
    MEMBERSHIPS ||--o{ ACTIVE_OCCUPANCY : grants

    FOOD_ITEMS ||--o{ WALKIN_ENTRIES : "ordered_in (JSON)"
    FOOD_ITEMS ||--o{ FOOD_ORDERS : "ordered_in (JSON)"
```

### Key Table Groups
1. **Identity & Facilities**: `employees`, `zones`, `arena_settings` (singleton row `id=1`).
2. **Members & Access**: `customers`, `membership_plans`, `memberships`, `active_occupancy`, `access_logs`.
3. **Admissions, Cafe & Finance**: `walkin_entries` (embeds `food_items_json` & `food_total_cents`), `food_items`, `food_orders`, `financial_transactions` (`source` in `walkin`, `membership`, `membership_renewal`, `food_order`), `expenses`.
4. **Operations & Audit**: `maintenance_tasks`, `maintenance_logs`, `audit_logs`, `audit_logs_archive`.

---

## 3. Core Feature Designs

### 3.1 Facility-Linked Memberships & Cascading Status
- Plans store `zone_access` as either `"both"`, `"all"`, a single facility ID (`"swimming_pool"`), or comma-separated facility IDs (`"swimming_pool,trampoline"`).
- `resolveZoneAccessList()` parses multi-facility strings and checks every referenced facility in `zones`.
- **Availability Guard**: `CreateMembership()` rejects issuance unless **every linked facility exists and has `status == 'open'`**.
- **Automatic Disablement**: When an admin updates a facility to `closed` or `maintenance` (`UpdateZone`) or deletes a facility (`DeleteZone`), `syncMembershipsForZoneChange` automatically marks affected `active` memberships as `disabled` so gate scans immediately deny entry with an explicit facility reason. Re-opening all required facilities lets an admin reactivate those memberships (`UpdateMembershipStatus` guards against activating while a facility remains non-open).

### 3.2 Integrated Walk-In & Food Menu Design
- **Single Source of Pricing (`resolveFoodItems`)**: Clients only submit `{ food_item_id, qty }`. The backend looks up current price and availability from `food_items`, rejects unknown or out-of-stock (`available = 0`) items, calculates `line_total_cents`, and returns itemized `WalkInFoodItem` objects.
- **Combined Walk-In Billing (`CreateWalkIn`)**:
  - `entryNet = max(0, (unit_price_cents * (kids_count + adults_count)) - discount_cents)`
  - `total_cents = entryNet + food_total_cents`
  - Cash tendered validation (`resolveCashTenderedAndChange`) runs against the combined `total_cents` so cash change is exact across ticket + snacks.
  - A single unified bill (`BILL-YYYYMMDD-XXXXXX`) is written to `walkin_entries` and `financial_transactions` and emailed/printed with itemized entry + popcorn/snacks/drinks rows.
- **Standalone Cafe Counter Orders (`CreateFoodOrder`)**:
  - Guests already inside can purchase popcorn, snacks, or drinks from the **Food & Snacks** tab (`CAFE-YYYYMMDD-XXXXXX`), creating a `food_orders` record and a `financial_transactions` ledger entry (`source = 'food_order'`, `zone_access = 'cafe'`).

### 3.3 Cash Payment & Change Calculation
- Shared validator `resolveCashTenderedAndChange(paymentMethod, totalCents, cashTenderedCents)`:
  - Non-cash methods (`upi`, `card`, `online`, `bank_transfer`): zeroes `cash_tendered_cents` and `cash_change_cents`.
  - Cash method (`cash`): if `cash_tendered_cents <= 0`, assumes exact cash (`cash_tendered_cents = total_cents`, `change = 0`); if `0 < cash_tendered_cents < total_cents`, returns validation error (`cash tendered is less than total payable`); otherwise returns `cash_change_cents = cash_tendered_cents - total_cents`.
  - Persisted on `memberships`, `walkin_entries`, `food_orders`, and `financial_transactions` so every receipt reprint preserves cash given and change returned.

### 3.4 Audit Retention Lifecycle & OpenXML `.xlsx` ZIP Exporter
1. **Active Window (0–30 days)**: All live actions write to `audit_logs`.
2. **Archival (> 1 month)**: `StartMaintenanceWorkers` ticks hourly (and immediately at startup), moving rows with `created_at < now - 1 month` inside an atomic SQLite transaction from `audit_logs` to `audit_logs_archive`.
3. **Export (`BuildZippedAuditExcel`)**: Generates a valid 2-sheet OpenXML `.xlsx` workbook (`Summary` metrics + `Audit Logs` table with 10 columns including scope & archived/exported timestamps) compressed with `archive/zip` into a `.zip` download (`playarena_audit_*.zip`), marking archived rows `exported_at`.
4. **Safe Cleanup**: `CleanupExportedAuditLogs()` deletes only rows in `audit_logs_archive` where `exported_at != ''`, refusing to purge unexported records.

### 3.5 SMTP Email Architecture & Gmail Auto-Configuration
- **Provider Inference (`ArenaSettings.ApplySMTPProviderDefaults`)**: Entering a `@gmail.com` / `@googlemail.com` (or Outlook/Zoho) `smtp_username` automatically populates `smtp_host` (`smtp.gmail.com`), `smtp_port` (`587`), and `smtp_from`, and removes spaces from pasted 16-character Google App Passwords.
- **Protocol Resilience (`internal/exporter/audit_zip_xlsx.go`)**:
  - Parses `host:port`, enforces 15s dial timeout, extracts bare RFC `mail.ParseAddress` envelope addresses (`MAIL FROM` / `RCPT TO`) while keeping display names in MIME headers, and attaches RFC `Date` and `Message-ID`.
  - Uses implicit TLS on port `465` and `STARTTLS` on port `587`.
  - Never calls `client.Auth` twice on a single closed socket (preventing `EOF` from masking Gmail `535` credential rejections); instead translates Gmail `535` errors into clear App Password instructions and only retries `AUTH LOGIN` on a fresh connection when a relay rejects `PLAIN` with `504`.
- **Observability**: Every customer registration/invoice email returns explicit `email_status` (`Sent to ...`, `Skipped (...)`, or `Failed: ...`), renders a banner inside receipt modals, logs failures to `playarena.log` and `audit_logs` (`action = 'email_failed'`), and can be pre-tested in Admin via `POST /api/v1/settings/test-email`.

---

## 4. Mobile & Cloud Adaptation Design
- **Member PWA (`/mobile`)**: Public read-only lookup by phone or QR token returning member/dependent QR passes, expiry/visit counts, facility status, and latest pool water chemistry (`Chlorine`, `pH`, `Temp`).
- **Staff Mobile Gate Scanner (`/scanner`)**: Lightweight standalone HTML5 camera/USB scanner UI authenticating with staff JWT credentials.
- **Cloud PostgreSQL Path**: Replacing `sqlite.go` with a PostgreSQL implementation satisfying `store.Store` (`internal/store/store.go`) and applying [migrations/postgres/001_init.sql](file:///c:/Users/salavala/OneDrive%20-%20RadiSys%20Corporation/Desktop/salavala/personal/PlayArena/migrations/postgres/001_init.sql) enables horizontal multi-instance deployment behind HTTPS.
