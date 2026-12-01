# PlayArena — Software Requirements Specification (SRS)

**Version:** 1.0.0  
**Last Updated:** December 1, 2026  
**Platform:** Windows Desktop (`PlayArena.exe` / `playarena.exe`), LAN Mobile/PWA (`/mobile`, `/scanner`), Cloud Container (`Dockerfile`)

---

## 1. Purpose & Product Scope

PlayArena is an offline-first center management platform designed for **Swimming Pools**, **Kids Play Areas**, and multi-activity family recreation centers. It unifies front-desk admissions, walk-in billing with refreshments ordering, family membership management, QR gate access control, pool water & facility maintenance tracking, financial auditing, automated email receipts, and long-term audit log archiving in a single self-contained executable.

---

## 2. User Roles & Permissions

PlayArena authenticates all staff members via JWT Bearer tokens (`POST /api/v1/auth/login`) and enforces permissions on both the REST API (`requireAuth` / `requireRole` middleware) and the UI sidebar (`allowed_tabs`).

| Role Identifier | Persona | Default Tab | Allowed UI Tabs |
| :--- | :--- | :--- | :--- |
| `admin` | Center Manager / Owner | `dashboard` | All 10 tabs: `dashboard`, `scanner`, `walkin`, `food`, `customers`, `memberships`, `maintenance`, `finance`, `audit`, `admin` |
| `front_desk` | Reception / Cashier | `dashboard` | 6 tabs: `dashboard`, `scanner`, `walkin`, `food`, `customers`, `memberships` |
| `maintenance` | Pool & Facility Technician | `maintenance` | 2 tabs: `dashboard`, `maintenance` |
| `lifeguard` | Poolside Safety Staff | `scanner` | 2 tabs: `dashboard`, `scanner` |
| `play_attendant` | Play Area Attendant | `scanner` | 2 tabs: `dashboard`, `scanner` |
| Member / Guardian | End Customer (Public PWA) | `/mobile` | Self-service mobile pass lookup & live pool safety view (`/mobile`) |

---

## 3. Functional Requirements

### FR-1: Authentication & Role-Based Access Control (RBAC)
- **FR-1.1:** Staff sign in with username and salted scrypt-verified password (`POST /api/v1/auth/login`) to obtain a 24-hour HS256 JWT token.
- **FR-1.2:** Every protected API route checks the JWT role against role groups (`rolesAdmin`, `rolesFrontDesk`, `rolesGate`, `rolesMaintenance`) and returns `403 Forbidden` for unauthorized actions.
- **FR-1.3:** The Desktop UI dynamically hides unauthorized navigation tabs, quick-audit search, and admin management controls based on `allowed_tabs`.
- **FR-1.4:** Only `admin` may manage staff accounts, plans, facilities, food catalog definitions, financial reports/expenses, center/SMTP settings, and audit retention/cleanup.

### FR-2: Dynamic Facilities & Zone Management
- **FR-2.1:** PlayArena comes seeded with **Swimming Pool** (`swimming_pool`) and **Kids Play Area** (`kids_play`), and admins can add custom facilities (`POST /api/v1/zones`) with custom capacity, walk-in rate, description, and age range.
- **FR-2.2:** Each facility maintains an operational status: `open`, `maintenance`, or `closed`.
- **FR-2.3:** Closed or under-maintenance facilities are automatically excluded from Walk-In admission selection and from active Membership plan selection.
- **FR-2.4:** Newly added facilities appear immediately in **Center Profile**, **Walk-In Area Selection**, **Gate Scanner**, **Maintenance**, and **Membership Plan** facility links.
- **FR-2.5:** Admins can delete unused facilities (`DELETE /api/v1/zones/{id}`); deletion is blocked if occupants are currently inside (`400 Bad Request`). Deleting or closing a facility automatically disables memberships/plans linked to it.

### FR-3: Member Registration, Dependents & Safety Documentation
- **FR-3.1:** Front desk / admin staff can register adult members and link dependent children (`guardian_id`, `is_minor`), storing DOB, emergency contact name/phone, and medical/allergy notes.
- **FR-3.2:** Supports capturing/uploading member portrait photos (`photo_data`), Aadhaar number (`aadhaar_number`), and Aadhaar document copy (`aadhaar_copy_data`), as well as recording signed liability waiver status (`waiver_signed`).
- **FR-3.3:** Staff can edit customer records (`PUT /api/v1/customers/{id}`) and delete members (`DELETE /api/v1/customers/{id}`, cascading associated memberships).
- **FR-3.4:** When customer emails are enabled and SMTP is configured, registering a member with an email address automatically sends a welcome confirmation email containing center details and waiver status.

### FR-4: Facility-Linked Membership Plans & QR Passes
- **FR-4.1:** Admins create membership plans (`unlimited`, `visit_pack`, `day_pass`) linked to **one or more facilities** (single facility ID, comma-separated facility IDs, `both`, or `all`).
- **FR-4.2:** Admins can edit plans, toggle `active` state, and delete unused plans (`DELETE /api/v1/plans/{id}`).
- **FR-4.3:** When issuing a membership, only plans where **all linked facilities exist and are `open`** are selectable. If any linked facility is closed, put in maintenance, or deleted, dependent active memberships automatically transition to `disabled`.
- **FR-4.4:** Issued memberships generate a unique `PA-...` QR token rendered via `/api/v1/passes/qr.png`, support percentage discounts, record mode of payment (`cash`, `upi`, `card`, `online`, `bank_transfer`), calculate cash change (`cash_tendered_cents` -> `cash_change_cents`), and allow renewals (`POST /api/v1/memberships/{id}/renew`), status updates (`active`/`frozen`/`cancelled`), and deletion (`DELETE /api/v1/memberships/{id}`).
- **FR-4.5:** Memberships support automatic HTML invoice emails on issuance and manual resend (`POST /api/v1/memberships/{id}/email`).

### FR-5: Dual-Mode QR Gate Access Control (`/scanner` & Desktop Scanner)
- **FR-5.1:** Accepts QR scans via USB keyboard-wedge scanners, desktop/mobile webcam (`BarcodeDetector` + bundled `jsQR`), or manual token entry.
- **FR-5.2:** Auto mode toggles Check-In and Check-Out cleanly; explicit `check_in` / `check_out` modes are also supported, along with staff forced check-out.
- **FR-5.3:** Gate validation enforces: (a) membership exists and is `active` (rejects `disabled`, `frozen`, `cancelled`, `expired`), (b) validity period (`start_date`..`end_date`), (c) remaining visits > 0 for visit packs, (d) signed liability waiver, (e) facility permission (`zone_access` matches target gate), (f) facility status is `open`, and (g) zone occupancy below `max_capacity`.
- **FR-5.4:** Every granted or denied attempt is persisted in `access_logs` with timestamp, reason, scanner mode, and staff actor.

### FR-6: Walk-In Guest Entry, Combined Billing & Integrated Food Ordering
- **FR-6.1:** Unregistered walk-in groups check in with guardian details (name, phone, optional email & Aadhaar), list of attending kids' names (minimum 1), adults count, open facility selection, entry percentage discount, and waiver confirmation.
- **FR-6.2:** Directly within the walk-in form, staff can add **Popcorn, Snacks, Cool Drinks, and Combos** (`food_items`) with category filtering and `+`/`−` quantities; the server computes `entry_total_cents`, `food_total_cents`, and combined `total_cents`.
- **FR-6.3:** Supports all payment methods; for `cash` payments, accepts customer-given amount (`cash_tendered_cents`), rejects underpayment, and computes `cash_change_cents`.
- **FR-6.4:** Generates a unique bill number (`BILL-YYYYMMDD-XXXXXX`), renders a printable receipt containing mode of payment, cash/change breakdown, and itemized food orders, records a `financial_transactions` entry, and emails the receipt if `guardian_email` and SMTP are configured (plus manual `POST /api/v1/walkins/{id}/email`).

### FR-7: Food & Snacks Menu & Counter Orders (`food` Tab)
- **FR-7.1:** Dedicated **🍿 Food & Snacks** tab categorized into `popcorn`, `snacks`, `cool_drinks`, `combo`, and `other`.
- **FR-7.2:** Pre-seeded with 10 starter items (salted/caramel popcorn tubs, fries, veg nuggets, grilled sandwich, soft drinks, juices, shakes, water, kids combo) on initial setup.
- **FR-7.3:** Admins can add, edit, toggle stock availability (`available`), and delete menu items (`/api/v1/food/items`).
- **FR-7.4:** Both `admin` and `front_desk` can place standalone counter food orders (`POST /api/v1/food/orders`) with cart quantity controls, cash tendered/change calculation, printable `CAFE-YYYYMMDD-XXXXXX` receipts, and Financial Audit recording (`source = 'food_order'`).

### FR-8: Employee Maintenance & Pool Safety Logging
- **FR-8.1:** Maintenance staff and admins create and manage maintenance tasks by zone, category (`water_quality`, `sanitization`, `equipment_safety`, `cleaning`, `repair`, `inspection`), priority, assignee, and due date.
- **FR-8.2:** Logging pool water chemistry (`chlorine_ppm`, `ph_level`, `water_temp_c`) automatically evaluates safety thresholds (`critical` if chlorine `< 0.5` or `> 5.0` or pH `< 6.8` or `> 8.0`; `attention` outside `1.0..3.0 ppm` / `7.2..7.8 pH`; otherwise `ok`).
- **FR-8.3:** Completing a task-linked maintenance log automatically marks the linked task `completed`.

### FR-9: Financial Audit & Expense Ledger
- **FR-9.1:** Aggregates revenue across **Daily**, **Weekly**, **Monthly**, and **Yearly** periods from walk-ins (entry + walk-in food), memberships/renewals, and standalone cafe food orders.
- **FR-9.2:** Breaks down revenue by facility (`by_zone`, including `cafe`), payment method (`cash`, `upi`, `card`, `online`, `bank_transfer`), and bucket (`Walk-In`, `Membership`, `Food`, `Total`, `Salaries & Exp.`, `Net Profit`).
- **FR-9.3:** Admins record employee salaries and operational expenses (`salary`, `maintenance`, `utilities`, `supplies`, `rent`, `marketing`, `other`) with printable `VCH-...` payment vouchers and combined CSV export.

### FR-10: Audit Trail, 1-Month Archiving, Zipped Excel Export & Cleanup
- **FR-10.1:** Immutable audit log captures authentication, CRUD actions, QR access decisions, maintenance updates, email delivery status, exports, and archive cleanups (`audit_logs`).
- **FR-10.2:** Supports fast indexed search by query string, entity type, action, actor, date range, and scope (`active`, `archived`, `all`).
- **FR-10.3:** Automated background hourly worker (`StartMaintenanceWorkers` / `RunAuditMaintenanceTick`) moves audit logs older than 1 month into `audit_logs_archive`. Admins can also trigger archiving on demand.
- **FR-10.4:** Admins export audit logs to an OpenXML `.xlsx` workbook inside a `.zip` archive (`GET /api/v1/audit/export-zip`), automatically marking archived logs `exported_at`.
- **FR-10.5:** Cleanup (`POST /api/v1/audit/cleanup`) only deletes archived logs that have already been exported (`exported_at != ''`), protecting unexported history.
- **FR-10.6:** Supports periodic (`daily`, `weekly`, `monthly`) and manual (`POST /api/v1/audit/email-now`) zipped Excel audit delivery via SMTP.

### FR-11: Center Profile, Multi-Currency & SMTP Email Delivery
- **FR-11.1:** Center Profile (`PUT /api/v1/settings`) configures center name, phone, address, center email (`arena_email` printed on receipts and used as `Reply-To`), currency code/symbol (INR, USD, EUR, GBP, AED, SGD, or custom), and walk-in base rates.
- **FR-11.2:** Email configuration supports global toggle (`customer_email_enabled`), one-click SMTP presets (`Gmail`, `Outlook / M365`, `Zoho`), automatic Gmail host/port/from inference when `@gmail.com` username is supplied, copied App Password whitespace normalization, `POST /api/v1/settings/test-email` verification, and transparent status reporting across UI toasts and receipt modals.

---

## 4. Non-Functional Requirements

| ID | Category | Requirement | Implementation |
| :--- | :--- | :--- | :--- |
| **NFR-1** | **Offline-First** | Desktop operation must work without internet access (except external SMTP mail delivery). | Single Go binary with embedded web assets (`web/embed.go`), embedded `jsQR.min.js`, and local SQLite DB. |
| **NFR-2** | **Concurrency & Durability** | Safe single-node persistence with crash resilience. | SQLite WAL mode (`PRAGMA journal_mode=WAL`), `busy_timeout=5000`, foreign keys enforced, `SetMaxOpenConns(1)`. |
| **NFR-3** | **Zero-CGO Portability** | Compile and install cleanly on Windows without C compiler toolchains or external runtimes. | Pure-Go `modernc.org/sqlite`, pure-Go OpenXML `.xlsx`/`.zip` exporter, stdlib `net/smtp` + `crypto/tls`. |
| **NFR-4** | **Security** | Strong password storage, scoped APIs, and secret hygiene. | Per-user salted `scrypt` password hashes; JWT expiry (`24h`); `SMTPPassword` stripped from `GET`/`PUT` settings JSON (`SMTPPasswordSet` flag returned instead). |
| **NFR-5** | **Windows Desktop UX** | Installed app writes safely outside `Program Files` / restricted directories. | Installed EXE stores DB & `playarena.log` under `%LOCALAPPDATA%\PlayArena\`; launches borderless Edge/Chrome `--app` window cleanly. |
| **NFR-6** | **Cloud Readiness** | Easy migration from desktop to multi-instance cloud hosting. | Abstract `store.Store` interface (`internal/store/store.go`), PostgreSQL schema (`migrations/postgres/001_init.sql`), `Dockerfile`, env-var configuration (`PLAYARENA_*`). |

---

## 5. Verification Traceability Matrix

| Requirement Area | Automated Test Coverage |
| :--- | :--- |
| Core E2E Workflow, Registration, Plans, QR | `TestEndToEndAPIWorkflow` ([server_test.go](file:///c:/Users/salavala/OneDrive%20-%20RadiSys%20Corporation/Desktop/salavala/personal/PlayArena/internal/api/server_test.go)), `TestQRScanLifecycleAndRules` ([sqlite_test.go](file:///c:/Users/salavala/OneDrive%20-%20RadiSys%20Corporation/Desktop/salavala/personal/PlayArena/internal/store/sqlite_test.go)) |
| RBAC Roles & Endpoint Guards | `TestRoleBasedAccessControl` ([server_test.go](file:///c:/Users/salavala/OneDrive%20-%20RadiSys%20Corporation/Desktop/salavala/personal/PlayArena/internal/api/server_test.go)) |
| Dynamic Facilities & Linked Memberships | `TestFacilityDeleteAndClosedWalkInExclusion`, `TestMembershipDisabledWhenFacilityClosedOrRemoved`, `TestMultiFacilityMembershipAndMemberDelete` ([server_test.go](file:///c:/Users/salavala/OneDrive%20-%20RadiSys%20Corporation/Desktop/salavala/personal/PlayArena/internal/api/server_test.go)) |
| Discounts, Cash Tendered & Change | `TestPercentageDiscountsOnWalkInAndMembership`, `TestCashTenderedChangeCalculationOnWalkInAndMembership` ([server_test.go](file:///c:/Users/salavala/OneDrive%20-%20RadiSys%20Corporation/Desktop/salavala/personal/PlayArena/internal/api/server_test.go)) |
| Food Menu & Integrated Walk-In Orders | `TestFoodMenuAndIntegratedWalkInOrdering` ([server_test.go](file:///c:/Users/salavala/OneDrive%20-%20RadiSys%20Corporation/Desktop/salavala/personal/PlayArena/internal/api/server_test.go)) |
| Audit Retention, Excel ZIP Export & Cleanup | `TestAuditHistoryRecordingAndFastQuery`, `TestAuditRetentionZippedExcelExportCleanupAndEmail` ([server_test.go](file:///c:/Users/salavala/OneDrive%20-%20RadiSys%20Corporation/Desktop/salavala/personal/PlayArena/internal/api/server_test.go)) |
| SMTP Transport, Gmail Auto-Defaults & Invoices | `TestCenterEmailAndCustomerRegistrationAndInvoiceEmails` ([server_test.go](file:///c:/Users/salavala/OneDrive%20-%20RadiSys%20Corporation/Desktop/salavala/personal/PlayArena/internal/api/server_test.go)), `TestSMTPHelpersNormalization`, `TestSendEmailHTMLOverMockAuthLoginSMTP`, `TestGmail535PreservesErrorInsteadOfEOF` ([audit_zip_xlsx_test.go](file:///c:/Users/salavala/OneDrive%20-%20RadiSys%20Corporation/Desktop/salavala/personal/PlayArena/internal/exporter/audit_zip_xlsx_test.go)) |
| Water Chemistry & Maintenance Safety | `TestWaiverAndPoolMaintenanceSafety` ([sqlite_test.go](file:///c:/Users/salavala/OneDrive%20-%20RadiSys%20Corporation/Desktop/salavala/personal/PlayArena/internal/store/sqlite_test.go)) |
