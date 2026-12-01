# PlayArena — REST API Reference

**Base URL:** `http://<host>:8080/api/v1`  
**Authentication:** `Authorization: Bearer <jwt_token>` (except Public endpoints)  
**Content Type:** `application/json; charset=utf-8` (CORS enabled for Desktop, LAN PWA, and mobile clients)

---

## 1. Public & Authentication Endpoints

| Method | Path | Auth | Description |
| :--- | :--- | :--- | :--- |
| `GET` | `/api/v1/health` | Public | Health check (`status`, `service`, `db_driver`, `cloud_ready`). |
| `POST` | `/api/v1/auth/login` | Public | Staff sign-in (`{username, password}`) -> returns `{token, employee, allowed_tabs, default_tab}`. |
| `GET` | `/api/v1/auth/me` | Any Staff | Current authenticated employee profile and role permissions. |
| `GET` | `/api/v1/passes/qr.png?token=...` | Public | Generates a 256×256 PNG QR code image for any pass token (`PA-...`). |
| `GET` | `/api/v1/mobile/pass?phone=...` or `?qr=...` | Public | Member mobile wallet lookup returning customer, dependents, memberships, zones, and latest pool check. |

---

## 2. Center Profile, Settings & Email Testing

| Method | Path | Allowed Roles | Description |
| :--- | :--- | :--- | :--- |
| `GET` | `/api/v1/settings` | Public | Reads center details (`arena_name`, `arena_email`, currency, walk-in prices, email schedule status). `smtp_password` is never returned; `smtp_password_set` indicates stored state. |
| `PUT` | `/api/v1/settings` | `admin` | Updates center profile, currency, walk-in prices, customer email toggle, audit email schedule, and SMTP settings (auto-applies `@gmail.com` / `@outlook.com` / `@zoho.com` host defaults when blank). |
| `POST` | `/api/v1/settings/test-email` | `admin` | Sends an SMTP test email using saved settings or unsaved request overrides (`{email, smtp_host, smtp_port, smtp_from, smtp_username, smtp_password}`). |

---

## 3. Facilities / Zones & Live Dashboard

| Method | Path | Allowed Roles | Description |
| :--- | :--- | :--- | :--- |
| `GET` | `/api/v1/dashboard` | Any Staff | Live occupancy counts, KPI summary, latest pool chemistry log, recent gate scans, and active occupants. |
| `GET` | `/api/v1/zones` | Any Staff | Lists all facilities with status (`open`, `maintenance`, `closed`), capacity, pricing, and current occupancy. |
| `POST` | `/api/v1/zones` | `admin` | Creates a new facility (`name`, `description`, `max_capacity`, `walkin_price_cents`, `min_age`, `max_age`, `status`). |
| `PUT` / `PATCH` | `/api/v1/zones/{id}` | `admin`, `maintenance` (notes/status); `admin` (all fields) | Updates facility capacity, rate, name, or status. Closing or putting a facility in maintenance disables dependent active memberships. |
| `DELETE` | `/api/v1/zones/{id}` | `admin` | Deletes a facility (blocked if occupants are currently inside); disables linked memberships. |

---

## 4. Customers & Registration

| Method | Path | Allowed Roles | Description |
| :--- | :--- | :--- | :--- |
| `GET` | `/api/v1/customers?q=...` | `admin`, `front_desk` | Lists or searches registered adults and minor dependents. |
| `POST` | `/api/v1/customers` | `admin`, `front_desk` | Registers a member (`full_name`, `phone`, `email`, `date_of_birth`, `guardian_id`, `is_minor`, `photo_data`, `aadhaar_number`, `aadhaar_copy_data`, `medical_notes`, `waiver_signed`). Sends welcome email if email is set and returns `email_status`. |
| `GET` | `/api/v1/customers/{id}` | `admin`, `front_desk` | Retrieves full member profile and safety documents. |
| `PUT` | `/api/v1/customers/{id}` | `admin`, `front_desk` | Updates member details, waiver status, and ID/photo documents. |
| `DELETE` | `/api/v1/customers/{id}` | `admin`, `front_desk` | Deletes a member (cascades associated memberships). |
| `POST` | `/api/v1/customers/{id}/email` | `admin`, `front_desk` | Manually sends/resends registration confirmation email (`{email}` override optional). |

---

## 5. Plans & Memberships

| Method | Path | Allowed Roles | Description |
| :--- | :--- | :--- | :--- |
| `GET` | `/api/v1/plans?include_inactive=true` | `admin`, `front_desk` | Lists membership plans (supports multi-facility `zone_access`). |
| `POST` | `/api/v1/plans` | `front_desk` / `admin` (handler enforces `admin`) | Creates a plan (`name`, `zone_access`, `plan_type`, `duration_days`, `total_visits`, `price_cents`, `active`). |
| `PUT` / `PATCH` / `DELETE` | `/api/v1/plans/{id}` | `admin` | Updates, enables/disables, or deletes a membership plan. |
| `GET` | `/api/v1/memberships?customer_id=...&status=...` | `admin`, `front_desk` | Lists memberships with customer and plan details. |
| `POST` | `/api/v1/memberships` | `admin`, `front_desk` | Issues a pass (`customer_id`, `plan_id`, `discount_percent`, `payment_method`, `cash_tendered_cents`). Requires all linked facilities to be `open`. Records finance ledger entry and sends invoice email if customer email exists. |
| `POST` | `/api/v1/memberships/{id}/renew` | `admin`, `front_desk` | Renews validity/visits with cash tendered/change tracking. |
| `PATCH` | `/api/v1/memberships/{id}/status` | `admin`, `front_desk` | Changes status (`active`, `frozen`, `cancelled`, `expired`, `disabled`). Reactivation requires all linked facilities to be `open`. |
| `DELETE` | `/api/v1/memberships/{id}` | `admin`, `front_desk` | Permanently deletes a membership pass. |
| `POST` | `/api/v1/memberships/{id}/email` | `admin`, `front_desk` | Manually sends/resends membership invoice email (`{email}` optional). |

---

## 6. QR Access Control

| Method | Path | Allowed Roles | Description |
| :--- | :--- | :--- | :--- |
| `POST` | `/api/v1/access/scan` | `admin`, `front_desk`, `lifeguard`, `play_attendant` | Validates QR token (`{qr_token, zone_id, action, scanner_mode}`) and executes `check_in` or `check_out`. |
| `POST` | `/api/v1/access/checkout` | `admin`, `front_desk`, `lifeguard`, `play_attendant` | Forces check-out for an active occupant (`{customer_id, zone_id}`). |
| `GET` | `/api/v1/access/occupants?zone_id=...` | `admin`, `front_desk`, `lifeguard`, `play_attendant` | Lists guests currently inside facilities. |
| `GET` | `/api/v1/access/logs?zone_id=...&limit=...` | `admin`, `front_desk`, `lifeguard`, `play_attendant` | Lists recent granted/denied gate scan logs. |

---

## 7. Walk-Ins & Food / Snacks Menu

| Method | Path | Allowed Roles | Description |
| :--- | :--- | :--- | :--- |
| `GET` | `/api/v1/walkins?status=...&limit=...` | `admin`, `front_desk` | Lists walk-in guest bills including attached `food_items`. |
| `POST` | `/api/v1/walkins` | `admin`, `front_desk` | Creates walk-in admission (`guardian_*`, `kids_names`, `kids_count`, `adults_count`, `zone_access`, `discount_percent`, `food_items: [{food_item_id, qty}]`, `payment_method`, `cash_tendered_cents`, `waiver_signed`). Sends combined invoice email if `guardian_email` provided. |
| `POST` | `/api/v1/walkins/{id}/checkout` | `admin`, `front_desk` | Marks walk-in party as `checked_out`. |
| `POST` | `/api/v1/walkins/{id}/email` | `admin`, `front_desk` | Sends/resends combined walk-in & food invoice email (`{email}` optional). |
| `GET` | `/api/v1/food/items?include_unavailable=true` | `admin`, `front_desk` | Lists Popcorn, Snacks, Cool Drinks & Combo items. |
| `POST` | `/api/v1/food/items` | `admin` | Adds a new food/drink menu item (`name`, `category`, `price_cents`, `description`, `available`). |
| `PUT` / `DELETE` | `/api/v1/food/items/{id}` | `admin` | Updates menu price/availability or removes a menu item. |
| `GET` | `/api/v1/food/orders?limit=...` | `admin`, `front_desk` | Lists standalone counter food orders (`CAFE-...`). |
| `POST` | `/api/v1/food/orders` | `admin`, `front_desk` | Places standalone counter order (`customer_name`, `customer_phone`, `items: [{food_item_id, qty}]`, `payment_method`, `cash_tendered_cents`, `notes`) and logs revenue. |

---

## 8. Staff, Maintenance, Finance & Audit

| Method | Path | Allowed Roles | Description |
| :--- | :--- | :--- | :--- |
| `GET` | `/api/v1/employees` | `admin`, `maintenance` | Lists staff accounts (without password hashes). |
| `POST` / `PUT` / `PATCH` | `/api/v1/employees` & `/api/v1/employees/{id}` | `admin` | Creates/updates staff members, roles, salaries, safety docs, and active flag. |
| `GET` / `POST` | `/api/v1/maintenance/tasks` & `PATCH .../tasks/{id}` | `admin`, `maintenance` | Creates and updates zone maintenance tasks. |
| `GET` / `POST` | `/api/v1/maintenance/logs` | `admin`, `maintenance` | Records pool water chemistry / sanitization inspections. |
| `GET` | `/api/v1/finance/report?period=daily\|weekly\|monthly\|yearly` | `admin` | Returns period revenue (`walkin`, `membership`, `food`), expenses, net profit, payment/facility breakdowns, and transaction/expense rows. |
| `GET` / `POST` / `DELETE` | `/api/v1/expenses` & `/api/v1/expenses/{id}` | `admin` | Manages salary and operational expense vouchers (`VCH-...`). |
| `GET` | `/api/v1/audit?q=...&entity_type=...&action=...&actor=...&from=...&to=...&scope=...` | `admin` | Queries `active`, `archived`, or `all` audit logs. |
| `GET` | `/api/v1/audit/stats` | `admin` | Active vs. archived vs. exported counts and last email status. |
| `POST` | `/api/v1/audit/archive` | `admin` | Manually archives audit rows older than 1 month (or `cutoff_days`). |
| `GET` | `/api/v1/audit/export-zip?scope=...` | `admin` | Downloads zipped OpenXML `.xlsx` audit workbook and marks archived rows exported. |
| `POST` | `/api/v1/audit/cleanup` | `admin` | Deletes only previously exported archived audit records. |
| `POST` | `/api/v1/audit/email-now` | `admin` | Emails zipped audit Excel report immediately using saved SMTP settings. |
