-- PlayArena SQLite Schema (001_init.sql)
PRAGMA foreign_keys = ON;

CREATE TABLE IF NOT EXISTS employees (
    id TEXT PRIMARY KEY,
    username TEXT NOT NULL UNIQUE,
    full_name TEXT NOT NULL,
    email TEXT NOT NULL DEFAULT '',
    phone TEXT NOT NULL DEFAULT '',
    role TEXT NOT NULL CHECK(role IN ('admin', 'front_desk', 'lifeguard', 'play_attendant', 'maintenance')),
    photo_data TEXT NOT NULL DEFAULT '',
    aadhaar_number TEXT NOT NULL DEFAULT '',
    aadhaar_copy_data TEXT NOT NULL DEFAULT '',
    monthly_salary_cents INTEGER NOT NULL DEFAULT 0,
    password_hash TEXT NOT NULL,
    active INTEGER NOT NULL DEFAULT 1,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS zones (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    max_capacity INTEGER NOT NULL DEFAULT 50,
    walkin_price_cents INTEGER NOT NULL DEFAULT 29900,
    party_price_cents INTEGER NOT NULL DEFAULT 499900,
    min_age INTEGER NOT NULL DEFAULT 0,
    max_age INTEGER NOT NULL DEFAULT 99,
    status TEXT NOT NULL DEFAULT 'open' CHECK(status IN ('open', 'maintenance', 'closed')),
    updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS customers (
    id TEXT PRIMARY KEY,
    full_name TEXT NOT NULL,
    phone TEXT NOT NULL,
    email TEXT NOT NULL DEFAULT '',
    date_of_birth TEXT NOT NULL DEFAULT '',
    emergency_contact_name TEXT NOT NULL DEFAULT '',
    emergency_contact_phone TEXT NOT NULL DEFAULT '',
    medical_notes TEXT NOT NULL DEFAULT '',
    waiver_signed INTEGER NOT NULL DEFAULT 0,
    waiver_signed_at TEXT NOT NULL DEFAULT '',
    guardian_id TEXT REFERENCES customers(id) ON DELETE SET NULL,
    is_minor INTEGER NOT NULL DEFAULT 0,
    photo_data TEXT NOT NULL DEFAULT '',
    aadhaar_number TEXT NOT NULL DEFAULT '',
    aadhaar_copy_data TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_customers_phone ON customers(phone);
CREATE INDEX IF NOT EXISTS idx_customers_guardian ON customers(guardian_id);

CREATE TABLE IF NOT EXISTS membership_plans (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    zone_access TEXT NOT NULL,
    plan_type TEXT NOT NULL CHECK(plan_type IN ('unlimited', 'visit_pack', 'day_pass')),
    duration_days INTEGER NOT NULL DEFAULT 30,
    total_visits INTEGER NOT NULL DEFAULT 0, -- 0 means unlimited for unlimited/day_pass
    price_cents INTEGER NOT NULL DEFAULT 0,
    currency TEXT NOT NULL DEFAULT 'INR',
    active INTEGER NOT NULL DEFAULT 1,
    created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS memberships (
    id TEXT PRIMARY KEY,
    customer_id TEXT NOT NULL REFERENCES customers(id) ON DELETE CASCADE,
    plan_id TEXT NOT NULL REFERENCES membership_plans(id),
    qr_token TEXT NOT NULL UNIQUE,
    status TEXT NOT NULL CHECK(status IN ('active', 'expired', 'frozen', 'cancelled', 'disabled')),
    start_date TEXT NOT NULL,
    end_date TEXT NOT NULL,
    remaining_visits INTEGER NOT NULL DEFAULT -1, -- -1 = unlimited
    discount_percent REAL NOT NULL DEFAULT 0,
    amount_paid_cents INTEGER NOT NULL DEFAULT 0,
    cash_tendered_cents INTEGER NOT NULL DEFAULT 0,
    cash_change_cents INTEGER NOT NULL DEFAULT 0,
    payment_method TEXT NOT NULL DEFAULT 'cash',
    created_by TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_memberships_qr ON memberships(qr_token);
CREATE INDEX IF NOT EXISTS idx_memberships_customer ON memberships(customer_id);

CREATE TABLE IF NOT EXISTS access_logs (
    id TEXT PRIMARY KEY,
    membership_id TEXT REFERENCES memberships(id) ON DELETE SET NULL,
    customer_id TEXT REFERENCES customers(id) ON DELETE SET NULL,
    qr_token TEXT NOT NULL,
    zone_id TEXT NOT NULL,
    action TEXT NOT NULL CHECK(action IN ('check_in', 'check_out', 'denied')),
    status TEXT NOT NULL CHECK(status IN ('granted', 'denied')),
    reason TEXT NOT NULL DEFAULT '',
    scanner_mode TEXT NOT NULL DEFAULT 'usb_scanner',
    scanned_by TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_access_logs_zone_time ON access_logs(zone_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_access_logs_customer ON access_logs(customer_id, created_at DESC);

CREATE TABLE IF NOT EXISTS active_occupancy (
    customer_id TEXT NOT NULL REFERENCES customers(id) ON DELETE CASCADE,
    zone_id TEXT NOT NULL REFERENCES zones(id) ON DELETE CASCADE,
    membership_id TEXT NOT NULL REFERENCES memberships(id) ON DELETE CASCADE,
    checked_in_at TEXT NOT NULL,
    checked_in_by TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (customer_id, zone_id)
);

CREATE TABLE IF NOT EXISTS maintenance_tasks (
    id TEXT PRIMARY KEY,
    zone_id TEXT NOT NULL,
    title TEXT NOT NULL,
    category TEXT NOT NULL CHECK(category IN ('water_quality', 'sanitization', 'equipment_safety', 'cleaning', 'repair', 'inspection')),
    description TEXT NOT NULL DEFAULT '',
    priority TEXT NOT NULL DEFAULT 'medium' CHECK(priority IN ('low', 'medium', 'high', 'critical')),
    status TEXT NOT NULL DEFAULT 'pending' CHECK(status IN ('pending', 'in_progress', 'completed', 'overdue')),
    assigned_to TEXT REFERENCES employees(id) ON DELETE SET NULL,
    due_at TEXT NOT NULL,
    completed_at TEXT NOT NULL DEFAULT '',
    created_by TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS maintenance_logs (
    id TEXT PRIMARY KEY,
    task_id TEXT REFERENCES maintenance_tasks(id) ON DELETE SET NULL,
    zone_id TEXT NOT NULL,
    employee_id TEXT REFERENCES employees(id) ON DELETE SET NULL,
    employee_name TEXT NOT NULL DEFAULT '',
    log_type TEXT NOT NULL CHECK(log_type IN ('pool_water_check', 'sanitization', 'safety_inspection', 'repair', 'general')),
    chlorine_ppm REAL,
    ph_level REAL,
    water_temp_c REAL,
    safety_status TEXT NOT NULL DEFAULT 'ok' CHECK(safety_status IN ('ok', 'attention', 'critical')),
    notes TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_maint_logs_zone ON maintenance_logs(zone_id, created_at DESC);

CREATE TABLE IF NOT EXISTS arena_settings (
    id INTEGER PRIMARY KEY CHECK(id = 1),
    arena_name TEXT NOT NULL DEFAULT 'PlayArena',
    arena_address TEXT NOT NULL DEFAULT '',
    arena_phone TEXT NOT NULL DEFAULT '',
    arena_email TEXT NOT NULL DEFAULT '',
    currency_code TEXT NOT NULL DEFAULT 'INR',
    currency_symbol TEXT NOT NULL DEFAULT '₹',
    walkin_pool_price_cents INTEGER NOT NULL DEFAULT 29900,
    walkin_kids_price_cents INTEGER NOT NULL DEFAULT 24900,
    walkin_both_price_cents INTEGER NOT NULL DEFAULT 44900,
    party_both_price_cents INTEGER NOT NULL DEFAULT 899900,
    party_packages_json TEXT NOT NULL DEFAULT '[]',
    customer_email_enabled INTEGER NOT NULL DEFAULT 1,
    audit_email_enabled INTEGER NOT NULL DEFAULT 0,
    audit_email_to TEXT NOT NULL DEFAULT '',
    audit_email_frequency TEXT NOT NULL DEFAULT 'weekly',
    smtp_host TEXT NOT NULL DEFAULT '',
    smtp_port INTEGER NOT NULL DEFAULT 587,
    smtp_username TEXT NOT NULL DEFAULT '',
    smtp_password TEXT NOT NULL DEFAULT '',
    smtp_from TEXT NOT NULL DEFAULT '',
    last_audit_export_at TEXT NOT NULL DEFAULT '',
    last_audit_email_sent_at TEXT NOT NULL DEFAULT '',
    last_audit_email_status TEXT NOT NULL DEFAULT '',
    updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS walkin_entries (
    id TEXT PRIMARY KEY,
    bill_number TEXT NOT NULL UNIQUE,
    guardian_name TEXT NOT NULL,
    guardian_phone TEXT NOT NULL,
    guardian_email TEXT NOT NULL DEFAULT '',
    guardian_aadhaar TEXT NOT NULL DEFAULT '',
    kids_names_json TEXT NOT NULL,
    kids_count INTEGER NOT NULL DEFAULT 1,
    adults_count INTEGER NOT NULL DEFAULT 0,
    zone_access TEXT NOT NULL,
    unit_price_cents INTEGER NOT NULL DEFAULT 0,
    discount_percent REAL NOT NULL DEFAULT 0,
    discount_cents INTEGER NOT NULL DEFAULT 0,
    food_items_json TEXT NOT NULL DEFAULT '[]',
    food_total_cents INTEGER NOT NULL DEFAULT 0,
    total_cents INTEGER NOT NULL DEFAULT 0,
    cash_tendered_cents INTEGER NOT NULL DEFAULT 0,
    cash_change_cents INTEGER NOT NULL DEFAULT 0,
    currency TEXT NOT NULL DEFAULT 'INR',
    payment_method TEXT NOT NULL DEFAULT 'upi',
    waiver_signed INTEGER NOT NULL DEFAULT 1,
    status TEXT NOT NULL DEFAULT 'inside' CHECK(status IN ('inside', 'checked_out')),
    notes TEXT NOT NULL DEFAULT '',
    created_by TEXT NOT NULL DEFAULT '',
    checked_in_at TEXT NOT NULL,
    checked_out_at TEXT NOT NULL DEFAULT ''
);

CREATE INDEX IF NOT EXISTS idx_walkin_status ON walkin_entries(status, checked_in_at DESC);

CREATE TABLE IF NOT EXISTS financial_transactions (
    id TEXT PRIMARY KEY,
    bill_number TEXT NOT NULL,
    source TEXT NOT NULL CHECK(source IN ('walkin', 'membership', 'membership_renewal', 'food_order', 'party_booking')),
    reference_id TEXT NOT NULL DEFAULT '',
    customer_name TEXT NOT NULL,
    customer_phone TEXT NOT NULL DEFAULT '',
    customer_email TEXT NOT NULL DEFAULT '',
    zone_access TEXT NOT NULL,
    kids_count INTEGER NOT NULL DEFAULT 0,
    amount_cents INTEGER NOT NULL DEFAULT 0,
    cash_tendered_cents INTEGER NOT NULL DEFAULT 0,
    cash_change_cents INTEGER NOT NULL DEFAULT 0,
    currency TEXT NOT NULL DEFAULT 'INR',
    payment_method TEXT NOT NULL DEFAULT 'upi',
    notes TEXT NOT NULL DEFAULT '',
    created_by TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_finance_created ON financial_transactions(created_at DESC);

CREATE TABLE IF NOT EXISTS expenses (
    id TEXT PRIMARY KEY,
    voucher_number TEXT NOT NULL UNIQUE,
    category TEXT NOT NULL CHECK(category IN ('salary', 'maintenance', 'utilities', 'supplies', 'rent', 'marketing', 'other')),
    title TEXT NOT NULL,
    employee_id TEXT REFERENCES employees(id) ON DELETE SET NULL,
    employee_name TEXT NOT NULL DEFAULT '',
    amount_cents INTEGER NOT NULL DEFAULT 0,
    currency TEXT NOT NULL DEFAULT 'INR',
    payment_method TEXT NOT NULL DEFAULT 'bank_transfer',
    expense_date TEXT NOT NULL,
    notes TEXT NOT NULL DEFAULT '',
    created_by TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_expenses_date ON expenses(expense_date DESC, created_at DESC);

CREATE TABLE IF NOT EXISTS audit_logs (
    id TEXT PRIMARY KEY,
    actor_id TEXT NOT NULL DEFAULT '',
    actor_username TEXT NOT NULL DEFAULT 'system',
    actor_role TEXT NOT NULL DEFAULT '',
    action TEXT NOT NULL,
    entity_type TEXT NOT NULL,
    entity_id TEXT NOT NULL DEFAULT '',
    summary TEXT NOT NULL,
    details_json TEXT NOT NULL DEFAULT '{}',
    ip_address TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_audit_created ON audit_logs(created_at DESC);
CREATE INDEX IF NOT EXISTS idx_audit_entity ON audit_logs(entity_type, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_audit_actor ON audit_logs(actor_username, created_at DESC);

CREATE TABLE IF NOT EXISTS audit_logs_archive (
    id TEXT PRIMARY KEY,
    actor_id TEXT NOT NULL DEFAULT '',
    actor_username TEXT NOT NULL DEFAULT 'system',
    actor_role TEXT NOT NULL DEFAULT '',
    action TEXT NOT NULL,
    entity_type TEXT NOT NULL,
    entity_id TEXT NOT NULL DEFAULT '',
    summary TEXT NOT NULL,
    details_json TEXT NOT NULL DEFAULT '{}',
    ip_address TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    archived_at TEXT NOT NULL,
    exported_at TEXT NOT NULL DEFAULT ''
);

CREATE INDEX IF NOT EXISTS idx_audit_arch_created ON audit_logs_archive(created_at DESC);
CREATE INDEX IF NOT EXISTS idx_audit_arch_exported ON audit_logs_archive(exported_at);

CREATE TABLE IF NOT EXISTS food_items (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    category TEXT NOT NULL DEFAULT 'snacks' CHECK(category IN ('popcorn', 'snacks', 'cool_drinks', 'combo', 'other')),
    description TEXT NOT NULL DEFAULT '',
    price_cents INTEGER NOT NULL DEFAULT 0,
    currency TEXT NOT NULL DEFAULT 'INR',
    available INTEGER NOT NULL DEFAULT 1,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_food_items_cat ON food_items(category, available);

CREATE TABLE IF NOT EXISTS food_orders (
    id TEXT PRIMARY KEY,
    order_number TEXT NOT NULL UNIQUE,
    walkin_id TEXT NOT NULL DEFAULT '',
    customer_name TEXT NOT NULL DEFAULT 'Counter Guest',
    customer_phone TEXT NOT NULL DEFAULT '',
    items_json TEXT NOT NULL,
    total_cents INTEGER NOT NULL DEFAULT 0,
    cash_tendered_cents INTEGER NOT NULL DEFAULT 0,
    cash_change_cents INTEGER NOT NULL DEFAULT 0,
    currency TEXT NOT NULL DEFAULT 'INR',
    payment_method TEXT NOT NULL DEFAULT 'cash',
    notes TEXT NOT NULL DEFAULT '',
    created_by TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_food_orders_created ON food_orders(created_at DESC);

CREATE TABLE IF NOT EXISTS party_bookings (
    id TEXT PRIMARY KEY,
    booking_number TEXT NOT NULL UNIQUE,
    host_name TEXT NOT NULL,
    host_phone TEXT NOT NULL,
    host_email TEXT NOT NULL DEFAULT '',
    birthday_kid_name TEXT NOT NULL DEFAULT '',
    birthday_kid_age INTEGER NOT NULL DEFAULT 0,
    party_date TEXT NOT NULL,
    start_time TEXT NOT NULL,
    end_time TEXT NOT NULL,
    zone_access TEXT NOT NULL,
    guests_count INTEGER NOT NULL DEFAULT 15,
    base_price_cents INTEGER NOT NULL DEFAULT 0,
    discount_percent REAL NOT NULL DEFAULT 0,
    discount_cents INTEGER NOT NULL DEFAULT 0,
    food_items_json TEXT NOT NULL DEFAULT '[]',
    food_total_cents INTEGER NOT NULL DEFAULT 0,
    total_cents INTEGER NOT NULL DEFAULT 0,
    cash_tendered_cents INTEGER NOT NULL DEFAULT 0,
    cash_change_cents INTEGER NOT NULL DEFAULT 0,
    currency TEXT NOT NULL DEFAULT 'INR',
    payment_method TEXT NOT NULL DEFAULT 'upi',
    status TEXT NOT NULL DEFAULT 'confirmed' CHECK(status IN ('confirmed', 'completed', 'cancelled')),
    notes TEXT NOT NULL DEFAULT '',
    created_by TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_party_date_status ON party_bookings(party_date, status);
