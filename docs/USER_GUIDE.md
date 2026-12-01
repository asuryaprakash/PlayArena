# PlayArena — Staff & Administrator User Guide

**Version:** 1.0.0  
**Last Updated:** December 1, 2026

---

## 1. Signing In & Demo Accounts

Open **PlayArena** from the Desktop shortcut (or run `PlayArena-Desktop.bat`). Sign in using your assigned staff credentials:

| Role | Demo Username | Demo Password | Purpose |
| :--- | :--- | :--- | :--- |
| **Admin** | `admin` | `admin123` | Full center configuration, facilities, plans, food menu, finance, audit & SMTP email setup |
| **Front Desk** | `desk` | `desk123` | Walk-in admission + snacks ordering, member registration, membership passes, counter cafe, QR gate |
| **Maintenance** | `maint` | `maint123` | Pool chlorine/pH/temperature logs, equipment inspections, and task queue |
| **Lifeguard** | `lifeguard` | `guard123` | Live dashboard & QR Gate check-in/check-out scanning |

> **Important:** Change default passwords for production use under **Admin → Staff Directory**.

---

## 2. Initial Center Setup (Admin)

Open **☁️ Zones, Staff & Mobile**:

1. **Center Profile & Currency Setup**:
   - Enter **Center Name**, **Center Phone**, **Center Email** (printed on customer bills/emails and used as `Reply-To`), and **Address**.
   - Choose a **Currency Preset** (`INR ₹`, `USD $`, etc.) and update per-facility Walk-In Rates & Combo Rate.
   - Click **Save Center Profile & Currency**.

2. **Email Delivery & Periodic Audit (Gmail / Outlook / Zoho)**:
   - Check **Send Member Registration & Invoices to Email** to automatically email confirmations and receipts whenever a member or guardian email is provided.
   - Click **Gmail (587)** (or **Outlook / M365 (587)** / **Zoho (587)**) to auto-fill host/port—or simply enter your `@gmail.com` address in **SMTP Username**, which auto-selects `smtp.gmail.com:587`.
   - **Gmail Requirement:** Enable Google **2-Step Verification**, create a 16-character **Google App Password**, and paste it into **SMTP Password** (normal Gmail passwords are rejected by Google).
   - Click **✉️ Send Test Email** to confirm live delivery, then click **Save Email Settings**.
   - Optionally check **Enable Periodic Audit Email Delivery**, set the schedule (`Daily` / `Weekly` / `Monthly`), and click **📧 Send Audit Zip Now** at any time.

3. **Manage Facilities / Zones**:
   - Add custom activities (e.g., *Trampoline Park*, *Soft Play*, *Skating Rink*) with capacity and walk-in price.
   - Toggle facility status (`open`, `maintenance`, `closed`). Closing or deleting a facility automatically disables dependent memberships and removes it from Walk-In admission options.

4. **Create Membership Plans**:
   - Select **Plan Type** (`Unlimited`, `Visit Pack`, `Day Pass`), duration, visit limit, price, and check one or more **Open Facilities** to link.

---

## 3. Daily Front Desk Operations

### 3.1 Walk-In Admission + Popcorn & Snacks Ordering (`🚶 Walk-In & Billing`)
1. Enter **Guardian Full Name**, **Phone**, and optional **Guardian Email** (to receive the bill automatically).
2. Enter attending **Kids Names** (use **+ Add Another Kid** for groups) and **Adults Entering**.
3. Select the **Area / Access** (only open facilities appear) and any **Entry Discount (%)**.
4. **Optional Refreshments**: Inside **🍿 Order Popcorn, Snacks & Cool Drinks**, filter by `Popcorn`, `Snacks`, `Cool Drinks`, or `Combos` and click **`+` / `−`** to add items right onto the walk-in bill.
5. Select **Payment Method**. When **Cash** is selected, enter **Cash Received** to view live **Change to Return**.
6. Confirm the liability waiver checkbox and click **🧾 Generate Bill & Check In**. A printable receipt (`BILL-...`) opens immediately with a **📧 Email Invoice** button.

### 3.2 Food & Snacks Menu & Counter Orders (`🍿 Food & Snacks`)
- **Guests Already Inside**: Click **+ Order** next to any Popcorn, Snack, Cool Drink, or Combo item on the left menu to build a counter cart, choose payment method (with cash change calculation), and click **🧾 Place Food Order & Print Bill** (`CAFE-...`).
- **Admin Menu Management**: Admins use the bottom-left **Add / Edit Menu Item** card to add new items, change prices, mark items **Out of Stock**, or remove items.

### 3.3 Member Registration & Membership Passes (`👨‍👧 Registration & Members`, `🎟️ Memberships & Passes`)
- Register parents and link child dependents with emergency contacts, medical notes, camera/file **Photo & Aadhaar ID**, and signed waiver.
- Issue facility-linked memberships (`unlimited`, `visit_pack`, `day_pass`) with percentage discount and cash change tracking. View or share QR passes (`/api/v1/passes/qr.png`) or link families to **`/mobile`**.

---

## 4. Gate Scanning & Mobile Access (`📷 QR Access Scanner`)

- Open **QR Access Scanner** on Desktop (or `http://<server-ip>:8080/scanner` on mobile).
- Choose the gate zone and mode (`Auto Check-In / Check-Out` recommended).
- Scan with a **USB Handheld QR Scanner**, **Device Camera**, or type/paste the `PA-...` token.
- PlayArena verifies active status, dates, remaining visits, signed waiver, zone permissions, facility status, and capacity before granting entry.

---

## 5. Pool & Facility Maintenance (`🛠️ Employee Maintenance`)

- Technicians submit pool chemistry checks (**Chlorine ppm**, **pH**, **Water Temp °C**), sanitization logs, and equipment safety checks.
- Readings outside safe thresholds automatically raise `attention` or `critical` status alerts visible on the Live Dashboard and Member Mobile Pass (`/mobile`).

---

## 6. Financial Audit & Audit History (`💰 Financial Audit`, `📜 Audit History`)

- **Financial Audit**: Toggle **Daily / Weekly / Monthly / Yearly** views to inspect **Walk-In**, **Membership**, **Food**, and **Net Profit** totals, record staff salary or operational expense vouchers (`VCH-...`), print receipts/vouchers, and export CSV ledgers.
- **Audit History**: Search across Active (`<= 1 month`), Archived (`> 1 month`), or All logs. Use **Export Zipped Excel (.xlsx + .zip)** before running **Cleanup Exported Archives**—cleanup safely removes only records already exported to `.zip`.
