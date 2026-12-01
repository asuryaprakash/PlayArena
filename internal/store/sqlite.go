package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"sort"
	"strings"
	"time"

	"playarena/internal/auth"
	"playarena/internal/models"
)

// SQLiteStore implements Store backed by a local SQLite database file.
type SQLiteStore struct {
	db        *sql.DB
	schemaSQL string
}

// NewSQLiteStore opens a SQLite connection using the modernc.org/sqlite driver.
func NewSQLiteStore(dsn string, schemaSQL string) (*SQLiteStore, error) {
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	// SQLite works best with a single writer connection to avoid SQLITE_BUSY under concurrency.
	db.SetMaxOpenConns(1)
	if _, err := db.Exec("PRAGMA journal_mode=WAL; PRAGMA foreign_keys=ON; PRAGMA busy_timeout=5000;"); err != nil {
		_ = db.Close()
		return nil, err
	}
	return &SQLiteStore{db: db, schemaSQL: schemaSQL}, nil
}

func (s *SQLiteStore) Close() error {
	return s.db.Close()
}

func (s *SQLiteStore) Migrate(ctx context.Context) error {
	var foodTableName string
	needSeedFood := errors.Is(
		s.db.QueryRowContext(ctx, `SELECT name FROM sqlite_master WHERE type='table' AND name='food_items'`).Scan(&foodTableName),
		sql.ErrNoRows,
	)

	if _, err := s.db.ExecContext(ctx, s.schemaSQL); err != nil {
		return err
	}
	// Backwards-compatible column migrations for existing local SQLite databases
	for _, table := range []string{"employees", "customers"} {
		for _, col := range []string{"photo_data", "aadhaar_number", "aadhaar_copy_data"} {
			if err := s.ensureColumn(ctx, table, col, "TEXT NOT NULL DEFAULT ''"); err != nil {
				return err
			}
		}
	}
	walkInSettingCols := map[string]string{
		"walkin_pool_price_cents": "INTEGER NOT NULL DEFAULT 29900",
		"walkin_kids_price_cents": "INTEGER NOT NULL DEFAULT 24900",
		"walkin_both_price_cents": "INTEGER NOT NULL DEFAULT 44900",
	}
	for col, def := range walkInSettingCols {
		if err := s.ensureColumn(ctx, "arena_settings", col, def); err != nil {
			return err
		}
	}
	for _, tbl := range []string{"memberships", "walkin_entries"} {
		if err := s.ensureColumn(ctx, tbl, "discount_percent", "REAL NOT NULL DEFAULT 0"); err != nil {
			return err
		}
	}
	if err := s.ensureColumn(ctx, "employees", "monthly_salary_cents", "INTEGER NOT NULL DEFAULT 0"); err != nil {
		return err
	}
	if err := s.ensureColumn(ctx, "zones", "walkin_price_cents", "INTEGER NOT NULL DEFAULT 29900"); err != nil {
		return err
	}
	if err := s.ensureColumn(ctx, "zones", "party_price_cents", "INTEGER NOT NULL DEFAULT 499900"); err != nil {
		return err
	}
	if err := s.ensureColumn(ctx, "arena_settings", "party_both_price_cents", "INTEGER NOT NULL DEFAULT 899900"); err != nil {
		return err
	}
	if err := s.ensureColumn(ctx, "arena_settings", "party_packages_json", "TEXT NOT NULL DEFAULT '[]'"); err != nil {
		return err
	}
	for _, col := range []string{"arena_address", "arena_phone", "arena_email", "audit_email_to", "smtp_host", "smtp_username", "smtp_password", "smtp_from", "last_audit_export_at", "last_audit_email_sent_at", "last_audit_email_status"} {
		if err := s.ensureColumn(ctx, "arena_settings", col, "TEXT NOT NULL DEFAULT ''"); err != nil {
			return err
		}
	}
	if err := s.ensureColumn(ctx, "arena_settings", "customer_email_enabled", "INTEGER NOT NULL DEFAULT 1"); err != nil {
		return err
	}
	if err := s.ensureColumn(ctx, "walkin_entries", "guardian_email", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if err := s.ensureColumn(ctx, "walkin_entries", "food_items_json", "TEXT NOT NULL DEFAULT '[]'"); err != nil {
		return err
	}
	if err := s.ensureColumn(ctx, "walkin_entries", "food_total_cents", "INTEGER NOT NULL DEFAULT 0"); err != nil {
		return err
	}
	if err := s.ensureColumn(ctx, "financial_transactions", "customer_email", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if err := s.ensureColumn(ctx, "arena_settings", "audit_email_enabled", "INTEGER NOT NULL DEFAULT 0"); err != nil {
		return err
	}
	if err := s.ensureColumn(ctx, "arena_settings", "audit_email_frequency", "TEXT NOT NULL DEFAULT 'weekly'"); err != nil {
		return err
	}
	if err := s.ensureColumn(ctx, "arena_settings", "smtp_port", "INTEGER NOT NULL DEFAULT 587"); err != nil {
		return err
	}
	for _, tbl := range []string{"memberships", "walkin_entries", "financial_transactions"} {
		for _, col := range []string{"cash_tendered_cents", "cash_change_cents"} {
			if err := s.ensureColumn(ctx, tbl, col, "INTEGER NOT NULL DEFAULT 0"); err != nil {
				return err
			}
		}
	}
	if err := s.ensureMembershipsDisabledStatus(ctx); err != nil {
		return err
	}
	if err := s.ensureFinancialTransactionsFoodSource(ctx); err != nil {
		return err
	}
	if needSeedFood {
		if err := s.seedDefaultFoodItems(ctx); err != nil {
			return err
		}
	}
	return nil
}

func (s *SQLiteStore) ensureFinancialTransactionsFoodSource(ctx context.Context) error {
	var ddl string
	err := s.db.QueryRowContext(ctx, `SELECT sql FROM sqlite_master WHERE type='table' AND name='financial_transactions'`).Scan(&ddl)
	if err != nil || (strings.Contains(ddl, "'food_order'") && strings.Contains(ddl, "'party_booking'")) {
		return err
	}
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	stmts := []string{
		`CREATE TABLE financial_transactions_v2 (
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
		)`,
		`INSERT INTO financial_transactions_v2 (id, bill_number, source, reference_id, customer_name, customer_phone, customer_email, zone_access, kids_count, amount_cents, cash_tendered_cents, cash_change_cents, currency, payment_method, notes, created_by, created_at)
		 SELECT id, bill_number, source, reference_id, customer_name, customer_phone, customer_email, zone_access, kids_count, amount_cents, cash_tendered_cents, cash_change_cents, currency, payment_method, notes, created_by, created_at FROM financial_transactions`,
		`DROP TABLE financial_transactions`,
		`ALTER TABLE financial_transactions_v2 RENAME TO financial_transactions`,
		`CREATE INDEX IF NOT EXISTS idx_finance_created ON financial_transactions(created_at DESC)`,
	}
	for _, stmt := range stmts {
		if _, err := conn.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}
	return nil
}

func (s *SQLiteStore) seedDefaultFoodItems(ctx context.Context) error {
	var cnt int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM food_items`).Scan(&cnt); err != nil || cnt > 0 {
		return err
	}
	now := nowISO()
	items := []struct {
		id, name, category, desc string
		price                    int
	}{
		{"food_popcorn_salted", "Classic Salted Popcorn (Regular)", "popcorn", "Freshly popped warm salted popcorn tub", 8000},
		{"food_popcorn_caramel", "Caramel Cheese Popcorn (Large)", "popcorn", "Sweet caramel & cheddar gourmet popcorn tub", 14000},
		{"food_fries", "Crispy French Fries", "snacks", "Golden salted fries with tomato ketchup dip", 9900},
		{"food_nuggets", "Veg Nuggets & Cheese Balls (6 pcs)", "snacks", "Crispy bite-sized cafe snacks for kids & families", 12900},
		{"food_sandwich", "Grilled Cheese Sandwich", "snacks", "Toasted classic cheese & sweet corn sandwich", 14900},
		{"food_cola", "Chilled Soft Drink (300ml)", "cool_drinks", "Cola / Lemon / Orange chilled can or bottle", 5000},
		{"food_juice", "Fresh Mango / Orange Juice", "cool_drinks", "Chilled fruit refresher (250ml)", 8000},
		{"food_shake", "Cold Coffee / Chocolate Shake", "cool_drinks", "Chilled blended cafe shake (300ml)", 11000},
		{"food_water", "Packaged Drinking Water (500ml)", "cool_drinks", "Sealed chilled mineral water bottle", 2000},
		{"food_combo_kids", "Kids Fun Combo", "combo", "Salted Popcorn + Crispy Fries + Chilled Soft Drink", 19900},
	}
	for _, it := range items {
		if _, err := s.db.ExecContext(ctx,
			`INSERT OR IGNORE INTO food_items (id, name, category, description, price_cents, currency, available, created_at, updated_at)
			 VALUES (?, ?, ?, ?, ?, 'INR', 1, ?, ?)`,
			it.id, it.name, it.category, it.desc, it.price, now, now,
		); err != nil {
			return err
		}
	}
	return nil
}

func (s *SQLiteStore) ensureMembershipsDisabledStatus(ctx context.Context) error {
	var ddl string
	err := s.db.QueryRowContext(ctx, `SELECT sql FROM sqlite_master WHERE type='table' AND name='memberships'`).Scan(&ddl)
	if err != nil || strings.Contains(ddl, "'disabled'") {
		return err
	}
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys = OFF`); err != nil {
		return err
	}
	defer func() { _, _ = conn.ExecContext(context.Background(), `PRAGMA foreign_keys = ON`) }()

	stmts := []string{
		`CREATE TABLE memberships_v2 (
			id TEXT PRIMARY KEY,
			customer_id TEXT NOT NULL REFERENCES customers(id) ON DELETE CASCADE,
			plan_id TEXT NOT NULL REFERENCES membership_plans(id),
			qr_token TEXT NOT NULL UNIQUE,
			status TEXT NOT NULL CHECK(status IN ('active', 'expired', 'frozen', 'cancelled', 'disabled')),
			start_date TEXT NOT NULL,
			end_date TEXT NOT NULL,
			remaining_visits INTEGER NOT NULL DEFAULT -1,
			discount_percent REAL NOT NULL DEFAULT 0,
			amount_paid_cents INTEGER NOT NULL DEFAULT 0,
			payment_method TEXT NOT NULL DEFAULT 'cash',
			created_by TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		)`,
		`INSERT INTO memberships_v2 (id, customer_id, plan_id, qr_token, status, start_date, end_date, remaining_visits, discount_percent, amount_paid_cents, payment_method, created_by, created_at, updated_at)
		 SELECT id, customer_id, plan_id, qr_token, status, start_date, end_date, remaining_visits, discount_percent, amount_paid_cents, payment_method, created_by, created_at, updated_at FROM memberships`,
		`DROP TABLE memberships`,
		`ALTER TABLE memberships_v2 RENAME TO memberships`,
		`CREATE INDEX IF NOT EXISTS idx_memberships_qr ON memberships(qr_token)`,
		`CREATE INDEX IF NOT EXISTS idx_memberships_customer ON memberships(customer_id)`,
	}
	for _, stmt := range stmts {
		if _, err := conn.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}
	return nil
}

func (s *SQLiteStore) ensureColumn(ctx context.Context, table, column, colDef string) error {
	rows, err := s.db.QueryContext(ctx, fmt.Sprintf("PRAGMA table_info(%s)", table))
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull int
		var dflt sql.NullString
		var pk int
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			return err
		}
		if name == column {
			return nil
		}
	}
	_, err = s.db.ExecContext(ctx, fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s %s", table, column, colDef))
	return err
}

func nowISO() string {
	return time.Now().UTC().Format(time.RFC3339)
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// SeedDefaults inserts initial zones, plans, demo staff, sample customers, passes, and maintenance items if empty.
func (s *SQLiteStore) SeedDefaults(ctx context.Context) error {
	var empCount int
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM employees").Scan(&empCount); err != nil {
		return err
	}
	if empCount > 0 {
		return nil
	}

	now := nowISO()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	// 0. Arena Settings (Indian Rupee + Center Details + Walk-in rates default)
	if _, err := tx.ExecContext(ctx,
		`INSERT OR IGNORE INTO arena_settings (id, arena_name, arena_address, arena_phone, arena_email, currency_code, currency_symbol, walkin_pool_price_cents, walkin_kids_price_cents, walkin_both_price_cents, customer_email_enabled, updated_at)
		 VALUES (1, 'PlayArena Center', '123 Sports Complex Road', '+91 98765 43210', '', 'INR', '₹', 29900, 24900, 44900, 1, ?)`, now,
	); err != nil {
		return err
	}

	// 1. Zones / Facilities
	zones := []struct {
		id, name, desc             string
		cap, price, pprice, minA, maxA int
	}{
		{"swimming_pool", "Swimming Pool", "Heated 25m lap & leisure pool with shallow kids splash lane", 40, 29900, 599900, 3, 99},
		{"kids_play", "Kids Play Area", "Indoor soft play, climbing frames, ball pit & toddler zone", 60, 24900, 499900, 1, 12},
	}
	for _, z := range zones {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO zones (id, name, description, max_capacity, walkin_price_cents, party_price_cents, min_age, max_age, status, updated_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, 'open', ?)`,
			z.id, z.name, z.desc, z.cap, z.price, z.pprice, z.minA, z.maxA, now,
		); err != nil {
			return err
		}
	}

	// 2. Demo Employees
	staff := []struct {
		id, user, name, email, phone, role, pass string
		salary                                   int
	}{
		{"emp_admin", "admin", "Aarav Sharma (Manager)", "admin@playarena.local", "555-0100", "admin", "admin123", 4500000},
		{"emp_desk", "desk", "Maya Lin (Front Desk)", "desk@playarena.local", "555-0101", "front_desk", "desk123", 2200000},
		{"emp_maint", "maint", "Carlos Vega (Pool & Facility Tech)", "maint@playarena.local", "555-0102", "maintenance", "maint123", 2500000},
		{"emp_guard", "lifeguard", "Liam O'Connor (Lifeguard)", "guard@playarena.local", "555-0103", "lifeguard", "guard123", 2400000},
	}
	for _, st := range staff {
		hash, err := auth.HashPassword(st.pass)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO employees (id, username, full_name, email, phone, role, monthly_salary_cents, password_hash, active, created_at, updated_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, 1, ?, ?)`,
			st.id, st.user, st.name, st.email, st.phone, st.role, st.salary, hash, now, now,
		); err != nil {
			return err
		}
	}

	// 3. Membership Plans (Indian Rupee defaults)
	plans := []struct {
		id, name, desc, zone, ptype string
		days, visits, price         int
	}{
		{"plan_pool_day", "Swimming Pool Day Pass", "Single full-day entry to the Swimming Pool", "swimming_pool", "day_pass", 1, 1, 29900},
		{"plan_pool_10", "Swimming Pool 10-Visit Pack", "10 flexible visits to the Swimming Pool (valid 90 days)", "swimming_pool", "visit_pack", 90, 10, 249900},
		{"plan_pool_month", "Swimming Pool Monthly Unlimited", "Unlimited monthly access to the Swimming Pool", "swimming_pool", "unlimited", 30, 0, 199900},
		{"plan_kids_day", "Kids Play Day Pass", "Full-day entry to the Kids Play Area", "kids_play", "day_pass", 1, 1, 24900},
		{"plan_kids_10", "Kids Play 10-Visit Pack", "10 flexible visits to Kids Play Area (valid 90 days)", "kids_play", "visit_pack", 90, 10, 199900},
		{"plan_kids_month", "Kids Play Monthly Unlimited", "Unlimited monthly Kids Play Area pass", "kids_play", "unlimited", 30, 0, 149900},
		{"plan_combo_month", "All-Access Combo Monthly", "Unlimited Swimming Pool + Kids Play Area access", "both", "unlimited", 30, 0, 299900},
		{"plan_combo_annual", "VIP Family Annual Pass", "365 days unlimited Swimming Pool + Kids Play Area", "both", "unlimited", 365, 0, 2499900},
	}
	for _, p := range plans {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO membership_plans (id, name, description, zone_access, plan_type, duration_days, total_visits, price_cents, currency, active, created_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, 'INR', 1, ?)`,
			p.id, p.name, p.desc, p.zone, p.ptype, p.days, p.visits, p.price, now,
		); err != nil {
			return err
		}
	}

	// 4. Sample Customers (Parent + Child) & Active Passes for immediate testing
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO customers (id, full_name, phone, email, date_of_birth, emergency_contact_name, emergency_contact_phone, medical_notes, waiver_signed, waiver_signed_at, guardian_id, is_minor, created_at, updated_at)
		 VALUES
		 ('cust_priya', 'Priya Patel', '9876543210', 'priya@example.com', '1990-05-14', 'Rohan Patel', '9876500001', '', 1, ?, NULL, 0, ?, ?),
		 ('cust_leo', 'Leo Patel', '9876543210', '', '2019-08-22', 'Priya Patel', '9876543210', 'Mild peanut allergy', 1, ?, 'cust_priya', 1, ?, ?)`,
		now, now, now, now, now, now,
	); err != nil {
		return err
	}

	endMonth := time.Now().UTC().AddDate(0, 0, 30).Format(time.RFC3339)
	endPack := time.Now().UTC().AddDate(0, 0, 90).Format(time.RFC3339)
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO memberships (id, customer_id, plan_id, qr_token, status, start_date, end_date, remaining_visits, amount_paid_cents, payment_method, created_by, created_at, updated_at)
		 VALUES
		 ('mem_demo_pool', 'cust_priya', 'plan_combo_month', 'PA-1001-POOL-PLAY', 'active', ?, ?, -1, 299900, 'card', 'admin', ?, ?),
		 ('mem_demo_kids', 'cust_leo', 'plan_kids_10', 'PA-2002-KIDS-PACK', 'active', ?, ?, 10, 199900, 'upi', 'admin', ?, ?)`,
		now, endMonth, now, now, now, endPack, now, now,
	); err != nil {
		return err
	}

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO financial_transactions (id, bill_number, source, reference_id, customer_name, customer_phone, zone_access, kids_count, amount_cents, currency, payment_method, notes, created_by, created_at)
		 VALUES
		 ('fin_seed1', 'MEM-1001', 'membership', 'mem_demo_pool', 'Priya Patel', '9876543210', 'both', 0, 299900, 'INR', 'card', 'All-Access Combo Monthly', 'admin', ?),
		 ('fin_seed2', 'MEM-2002', 'membership', 'mem_demo_kids', 'Leo Patel', '9876543210', 'kids_play', 1, 199900, 'INR', 'upi', 'Kids Play 10-Visit Pack', 'admin', ?)`,
		now, now,
	); err != nil {
		return err
	}

	// 5. Initial Maintenance Tasks & Pool Water Check Log
	dueSoon := time.Now().UTC().Add(2 * time.Hour).Format(time.RFC3339)
	dueLater := time.Now().UTC().Add(5 * time.Hour).Format(time.RFC3339)
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO maintenance_tasks (id, zone_id, title, category, description, priority, status, assigned_to, due_at, completed_at, created_by, created_at, updated_at)
		 VALUES
		 ('task_pool_chem', 'swimming_pool', 'Afternoon Chlorine & pH Balance Check', 'water_quality', 'Test free chlorine (1.0-3.0 ppm), pH (7.2-7.8), and water temperature.', 'high', 'pending', 'emp_maint', ?, '', 'admin', ?, ?),
		 ('task_kids_san', 'kids_play', 'Ball Pit & Soft Mat Sanitization', 'sanitization', 'Spray food-safe disinfectant on ball pit surface, slides, and climbing nets.', 'medium', 'pending', 'emp_maint', ?, '', 'admin', ?, ?)`,
		dueSoon, now, now, dueLater, now, now,
	); err != nil {
		return err
	}

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO maintenance_logs (id, task_id, zone_id, employee_id, employee_name, log_type, chlorine_ppm, ph_level, water_temp_c, safety_status, notes, created_at)
		 VALUES ('mlog_seed1', NULL, 'swimming_pool', 'emp_maint', 'Carlos Vega (Pool & Facility Tech)', 'pool_water_check', 2.1, 7.4, 28.0, 'ok', 'Morning opening check passed. Filtration pressure normal.', ?)`,
		now,
	); err != nil {
		return err
	}

	return tx.Commit()
}

// --- Employees ---

func (s *SQLiteStore) GetEmployeeByUsername(ctx context.Context, username string) (*models.Employee, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT id, username, full_name, email, phone, role, photo_data, aadhaar_number, aadhaar_copy_data, monthly_salary_cents, password_hash, active, created_at, updated_at
		 FROM employees WHERE LOWER(username) = LOWER(?)`, strings.TrimSpace(username))
	var e models.Employee
	var activeInt int
	if err := row.Scan(&e.ID, &e.Username, &e.FullName, &e.Email, &e.Phone, &e.Role, &e.PhotoData, &e.AadhaarNumber, &e.AadhaarCopyData, &e.MonthlySalaryCents, &e.PasswordHash, &activeInt, &e.CreatedAt, &e.UpdatedAt); err != nil {
		return nil, err
	}
	e.Active = activeInt == 1
	return &e, nil
}

func (s *SQLiteStore) GetEmployeeByID(ctx context.Context, id string) (*models.Employee, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT id, username, full_name, email, phone, role, photo_data, aadhaar_number, aadhaar_copy_data, monthly_salary_cents, password_hash, active, created_at, updated_at
		 FROM employees WHERE id = ?`, id)
	var e models.Employee
	var activeInt int
	if err := row.Scan(&e.ID, &e.Username, &e.FullName, &e.Email, &e.Phone, &e.Role, &e.PhotoData, &e.AadhaarNumber, &e.AadhaarCopyData, &e.MonthlySalaryCents, &e.PasswordHash, &activeInt, &e.CreatedAt, &e.UpdatedAt); err != nil {
		return nil, err
	}
	e.Active = activeInt == 1
	return &e, nil
}

func (s *SQLiteStore) ListEmployees(ctx context.Context) ([]models.Employee, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, username, full_name, email, phone, role, photo_data, aadhaar_number, aadhaar_copy_data, monthly_salary_cents, active, created_at, updated_at
		 FROM employees ORDER BY created_at ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []models.Employee{}
	for rows.Next() {
		var e models.Employee
		var activeInt int
		if err := rows.Scan(&e.ID, &e.Username, &e.FullName, &e.Email, &e.Phone, &e.Role, &e.PhotoData, &e.AadhaarNumber, &e.AadhaarCopyData, &e.MonthlySalaryCents, &activeInt, &e.CreatedAt, &e.UpdatedAt); err != nil {
			return nil, err
		}
		e.Active = activeInt == 1
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *SQLiteStore) CreateEmployee(ctx context.Context, emp models.Employee) (*models.Employee, error) {
	if emp.ID == "" {
		emp.ID = auth.NewID("emp")
	}
	now := nowISO()
	emp.CreatedAt = now
	emp.UpdatedAt = now
	emp.Active = true
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO employees (id, username, full_name, email, phone, role, photo_data, aadhaar_number, aadhaar_copy_data, monthly_salary_cents, password_hash, active, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 1, ?, ?)`,
		emp.ID, strings.TrimSpace(emp.Username), strings.TrimSpace(emp.FullName), emp.Email, emp.Phone, emp.Role,
		emp.PhotoData, strings.TrimSpace(emp.AadhaarNumber), emp.AadhaarCopyData, emp.MonthlySalaryCents, emp.PasswordHash, now, now,
	)
	if err != nil {
		return nil, err
	}
	emp.PasswordHash = ""
	return &emp, nil
}

func (s *SQLiteStore) UpdateEmployee(ctx context.Context, emp models.Employee) (*models.Employee, error) {
	now := nowISO()
	var res sql.Result
	var err error
	if emp.PasswordHash != "" {
		res, err = s.db.ExecContext(ctx,
			`UPDATE employees
			 SET username=?, full_name=?, email=?, phone=?, role=?, photo_data=?, aadhaar_number=?, aadhaar_copy_data=?, monthly_salary_cents=?, password_hash=?, active=?, updated_at=?
			 WHERE id=?`,
			strings.TrimSpace(emp.Username), strings.TrimSpace(emp.FullName), emp.Email, emp.Phone, emp.Role,
			emp.PhotoData, strings.TrimSpace(emp.AadhaarNumber), emp.AadhaarCopyData, emp.MonthlySalaryCents, emp.PasswordHash, boolToInt(emp.Active), now, emp.ID,
		)
	} else {
		res, err = s.db.ExecContext(ctx,
			`UPDATE employees
			 SET username=?, full_name=?, email=?, phone=?, role=?, photo_data=?, aadhaar_number=?, aadhaar_copy_data=?, monthly_salary_cents=?, active=?, updated_at=?
			 WHERE id=?`,
			strings.TrimSpace(emp.Username), strings.TrimSpace(emp.FullName), emp.Email, emp.Phone, emp.Role,
			emp.PhotoData, strings.TrimSpace(emp.AadhaarNumber), emp.AadhaarCopyData, emp.MonthlySalaryCents, boolToInt(emp.Active), now, emp.ID,
		)
	}
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, sql.ErrNoRows
	}
	updated, err := s.GetEmployeeByID(ctx, emp.ID)
	if err != nil {
		return nil, err
	}
	updated.PasswordHash = ""
	return updated, nil
}

func (s *SQLiteStore) UpdateEmployeeActive(ctx context.Context, id string, active bool) error {
	_, err := s.db.ExecContext(ctx, `UPDATE employees SET active = ?, updated_at = ? WHERE id = ?`, boolToInt(active), nowISO(), id)
	return err
}

// --- Zones / Facilities ---

func (s *SQLiteStore) ListZones(ctx context.Context) ([]models.Zone, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT z.id, z.name, z.description, z.max_capacity,
		        (SELECT COUNT(*) FROM active_occupancy ao WHERE ao.zone_id = z.id)
		        + COALESCE((SELECT SUM(w.kids_count + w.adults_count) FROM walkin_entries w WHERE w.status = 'inside' AND (w.zone_access = z.id OR w.zone_access = 'both' OR w.zone_access = 'all')), 0) AS occ,
		        z.walkin_price_cents, z.party_price_cents, z.min_age, z.max_age, z.status, z.updated_at
		 FROM zones z ORDER BY z.id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.Zone{}
	for rows.Next() {
		var z models.Zone
		if err := rows.Scan(&z.ID, &z.Name, &z.Description, &z.MaxCapacity, &z.CurrentOccupancy, &z.WalkInPriceCents, &z.PartyPriceCents, &z.MinAge, &z.MaxAge, &z.Status, &z.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, z)
	}
	return out, rows.Err()
}

func slugifyZoneID(name string) string {
	var b strings.Builder
	prevUnderscore := false
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			prevUnderscore = false
		} else if !prevUnderscore {
			b.WriteRune('_')
			prevUnderscore = true
		}
	}
	s := strings.Trim(b.String(), "_")
	if s == "" || s == "both" || s == "all" {
		return auth.NewID("fac")
	}
	return s
}

func (s *SQLiteStore) CreateZone(ctx context.Context, z models.Zone) (*models.Zone, error) {
	z.Name = strings.TrimSpace(z.Name)
	if z.Name == "" {
		return nil, errors.New("facility name is required")
	}
	if strings.TrimSpace(z.ID) == "" {
		z.ID = slugifyZoneID(z.Name)
	} else {
		z.ID = slugifyZoneID(z.ID)
	}
	if z.MaxCapacity <= 0 {
		z.MaxCapacity = 40
	}
	if z.MaxAge <= 0 {
		z.MaxAge = 99
	}
	if z.Status == "" {
		z.Status = "open"
	}
	if z.PartyPriceCents <= 0 {
		z.PartyPriceCents = 499900
	}
	now := nowISO()
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO zones (id, name, description, max_capacity, walkin_price_cents, party_price_cents, min_age, max_age, status, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		z.ID, z.Name, strings.TrimSpace(z.Description), z.MaxCapacity, z.WalkInPriceCents, z.PartyPriceCents, z.MinAge, z.MaxAge, z.Status, now,
	)
	if err != nil {
		return nil, err
	}
	zones, err := s.ListZones(ctx)
	if err != nil {
		return nil, err
	}
	for i := range zones {
		if zones[i].ID == z.ID {
			return &zones[i], nil
		}
	}
	return &z, nil
}

func (s *SQLiteStore) UpdateZone(ctx context.Context, z models.Zone) (*models.Zone, error) {
	now := nowISO()
	if z.MaxCapacity <= 0 {
		z.MaxCapacity = 40
	}
	if z.Status == "" {
		z.Status = "open"
	}
	var res sql.Result
	var err error
	if strings.TrimSpace(z.Name) != "" {
		if z.MaxAge <= 0 {
			z.MaxAge = 99
		}
		res, err = s.db.ExecContext(ctx,
			`UPDATE zones SET name=?, description=?, max_capacity=?, walkin_price_cents=?, party_price_cents=CASE WHEN ?>0 THEN ? ELSE party_price_cents END, min_age=?, max_age=?, status=?, updated_at=? WHERE id=?`,
			strings.TrimSpace(z.Name), strings.TrimSpace(z.Description), z.MaxCapacity, z.WalkInPriceCents, z.PartyPriceCents, z.PartyPriceCents, z.MinAge, z.MaxAge, z.Status, now, z.ID,
		)
	} else {
		res, err = s.db.ExecContext(ctx,
			`UPDATE zones SET max_capacity=?, walkin_price_cents=CASE WHEN ?>0 THEN ? ELSE walkin_price_cents END, party_price_cents=CASE WHEN ?>0 THEN ? ELSE party_price_cents END, status=?, updated_at=? WHERE id=?`,
			z.MaxCapacity, z.WalkInPriceCents, z.WalkInPriceCents, z.PartyPriceCents, z.PartyPriceCents, z.Status, now, z.ID,
		)
	}
	if err != nil {
		return nil, err
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return nil, sql.ErrNoRows
	}
	if z.WalkInPriceCents > 0 {
		if z.ID == "swimming_pool" {
			_, _ = s.db.ExecContext(ctx, `UPDATE arena_settings SET walkin_pool_price_cents=? WHERE id=1`, z.WalkInPriceCents)
		} else if z.ID == "kids_play" {
			_, _ = s.db.ExecContext(ctx, `UPDATE arena_settings SET walkin_kids_price_cents=? WHERE id=1`, z.WalkInPriceCents)
		}
	}
	if err := s.syncFacilityLinkedMemberships(ctx, z.ID, z.Status); err != nil {
		return nil, err
	}
	zones, err := s.ListZones(ctx)
	if err != nil {
		return nil, err
	}
	for i := range zones {
		if zones[i].ID == z.ID {
			return &zones[i], nil
		}
	}
	return nil, sql.ErrNoRows
}

func parseZoneAccess(zoneAccess string) []string {
	parts := strings.Split(zoneAccess, ",")
	seen := map[string]bool{}
	var out []string
	for _, p := range parts {
		id := strings.TrimSpace(p)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

func normalizeZoneAccess(zoneAccess string) string {
	trimmed := strings.TrimSpace(zoneAccess)
	if trimmed == "both" || trimmed == "all" {
		return trimmed
	}
	return strings.Join(parseZoneAccess(trimmed), ",")
}

func zoneAccessMatchesZone(zoneAccess, zoneID string) bool {
	if zoneAccess == "both" || zoneAccess == "all" {
		return true
	}
	for _, id := range parseZoneAccess(zoneAccess) {
		if id == zoneID {
			return true
		}
	}
	return false
}

func evaluateZoneAccessStatus(zoneAccess string, zones []models.Zone) (allExist bool, anyClosed bool, allOpen bool, msg string) {
	if zoneAccess == "both" || zoneAccess == "all" {
		if len(zones) < 2 {
			return false, true, false, "combo plan requires at least 2 facilities"
		}
		closedCount := 0
		openCount := 0
		for _, z := range zones {
			if z.Status == "closed" {
				closedCount++
			}
			if z.Status == "open" {
				openCount++
			}
		}
		// Disable combo when fewer than 2 facilities remain open (when closed) or any facility is not open for new sales
		if closedCount > 0 && openCount < 2 {
			return true, true, false, "combo facilities are closed"
		}
		if openCount < 2 || closedCount > 0 {
			return true, closedCount > 0, false, "not all combo facilities are open"
		}
		return true, false, openCount == len(zones), ""
	}

	ids := parseZoneAccess(zoneAccess)
	if len(ids) == 0 {
		return false, true, false, "at least 1 facility must be linked"
	}
	byID := make(map[string]models.Zone, len(zones))
	for _, z := range zones {
		byID[z.ID] = z
	}
	allOpen = true
	for _, id := range ids {
		z, ok := byID[id]
		if !ok {
			return false, false, false, fmt.Sprintf("linked facility %q does not exist or was removed", id)
		}
		if z.Status == "closed" {
			return true, true, false, fmt.Sprintf("linked facility %s is closed", z.Name)
		}
		if z.Status != "open" {
			allOpen = false
			if msg == "" {
				msg = fmt.Sprintf("linked facility %s is currently %s", z.Name, z.Status)
			}
		}
	}
	return true, false, allOpen, msg
}

func (s *SQLiteStore) syncFacilityLinkedMemberships(ctx context.Context, zoneID, newStatus string) error {
	now := nowISO()
	zones, err := s.ListZones(ctx)
	if err != nil {
		return err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, zone_access FROM membership_plans`)
	if err != nil {
		return err
	}
	type planRef struct{ id, za string }
	var plans []planRef
	for rows.Next() {
		var p planRef
		if err := rows.Scan(&p.id, &p.za); err != nil {
			rows.Close()
			return err
		}
		plans = append(plans, p)
	}
	rows.Close()

	for _, p := range plans {
		allExist, anyClosed, allOpen, _ := evaluateZoneAccessStatus(p.za, zones)
		if !allExist || anyClosed {
			if _, err := s.db.ExecContext(ctx, `UPDATE membership_plans SET active = 0 WHERE id = ?`, p.id); err != nil {
				return err
			}
			if _, err := s.db.ExecContext(ctx,
				`UPDATE memberships SET status = 'disabled', updated_at = ?
				 WHERE status IN ('active', 'frozen') AND plan_id = ?`,
				now, p.id,
			); err != nil {
				return err
			}
		} else if newStatus == "open" && allOpen && (p.za == "both" || p.za == "all" || zoneAccessMatchesZone(p.za, zoneID)) {
			if _, err := s.db.ExecContext(ctx, `UPDATE membership_plans SET active = 1 WHERE id = ?`, p.id); err != nil {
				return err
			}
			if _, err := s.db.ExecContext(ctx,
				`UPDATE memberships SET status = 'active', updated_at = ?
				 WHERE status = 'disabled' AND end_date > ? AND remaining_visits != 0 AND plan_id = ?`,
				now, now, p.id,
			); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *SQLiteStore) DeleteZone(ctx context.Context, id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return errors.New("facility id is required")
	}
	zones, err := s.ListZones(ctx)
	if err != nil {
		return err
	}
	var target *models.Zone
	for i := range zones {
		if zones[i].ID == id {
			target = &zones[i]
			break
		}
	}
	if target == nil {
		return sql.ErrNoRows
	}
	if target.CurrentOccupancy > 0 {
		return fmt.Errorf("cannot delete %s while %d guests are checked in — check them out first", target.Name, target.CurrentOccupancy)
	}
	if err := func() error {
		conn, err := s.db.Conn(ctx)
		if err != nil {
			return err
		}
		defer conn.Close()
		if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys = OFF`); err != nil {
			return err
		}
		defer func() { _, _ = conn.ExecContext(context.Background(), `PRAGMA foreign_keys = ON`) }()

		res, err := conn.ExecContext(ctx, `DELETE FROM zones WHERE id = ?`, id)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return sql.ErrNoRows
		}
		return nil
	}(); err != nil {
		return err
	}
	return s.syncFacilityLinkedMemberships(ctx, id, "deleted")
}

// --- Customers ---

func scanCustomerRow(scanner interface{ Scan(...interface{}) error }) (models.Customer, error) {
	var c models.Customer
	var waiverInt, minorInt int
	var guardianID, guardianName sql.NullString
	err := scanner.Scan(
		&c.ID, &c.FullName, &c.Phone, &c.Email, &c.DateOfBirth,
		&c.EmergencyContactName, &c.EmergencyContactPhone, &c.MedicalNotes,
		&waiverInt, &c.WaiverSignedAt, &guardianID, &guardianName, &minorInt,
		&c.PhotoData, &c.AadhaarNumber, &c.AadhaarCopyData, &c.CreatedAt, &c.UpdatedAt,
	)
	if err != nil {
		return c, err
	}
	c.WaiverSigned = waiverInt == 1
	c.IsMinor = minorInt == 1
	c.GuardianID = guardianID.String
	c.GuardianName = guardianName.String
	return c, nil
}

const customerSelectSQL = `
SELECT c.id, c.full_name, c.phone, c.email, c.date_of_birth,
       c.emergency_contact_name, c.emergency_contact_phone, c.medical_notes,
       c.waiver_signed, c.waiver_signed_at, c.guardian_id, g.full_name, c.is_minor,
       c.photo_data, c.aadhaar_number, c.aadhaar_copy_data, c.created_at, c.updated_at
FROM customers c
LEFT JOIN customers g ON g.id = c.guardian_id
`

func (s *SQLiteStore) ListCustomers(ctx context.Context, query string) ([]models.Customer, error) {
	q := strings.TrimSpace(query)
	var rows *sql.Rows
	var err error
	if q == "" {
		rows, err = s.db.QueryContext(ctx, customerSelectSQL+` ORDER BY c.created_at DESC`)
	} else {
		like := "%" + q + "%"
		rows, err = s.db.QueryContext(ctx, customerSelectSQL+` WHERE c.full_name LIKE ? OR c.phone LIKE ? OR c.email LIKE ? ORDER BY c.created_at DESC`, like, like, like)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []models.Customer{}
	for rows.Next() {
		c, err := scanCustomerRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *SQLiteStore) GetCustomer(ctx context.Context, id string) (*models.Customer, error) {
	row := s.db.QueryRowContext(ctx, customerSelectSQL+` WHERE c.id = ?`, id)
	c, err := scanCustomerRow(row)
	if err != nil {
		return nil, err
	}
	return &c, nil
}

func (s *SQLiteStore) GetCustomerByPhone(ctx context.Context, phone string) (*models.Customer, error) {
	row := s.db.QueryRowContext(ctx, customerSelectSQL+` WHERE c.phone = ? ORDER BY c.is_minor ASC, c.created_at ASC LIMIT 1`, strings.TrimSpace(phone))
	c, err := scanCustomerRow(row)
	if err != nil {
		return nil, err
	}
	return &c, nil
}

func (s *SQLiteStore) CreateCustomer(ctx context.Context, c models.Customer) (*models.Customer, error) {
	if c.ID == "" {
		c.ID = auth.NewID("cust")
	}
	now := nowISO()
	c.CreatedAt = now
	c.UpdatedAt = now
	if c.WaiverSigned && c.WaiverSignedAt == "" {
		c.WaiverSignedAt = now
	}
	var guardianParam interface{}
	if strings.TrimSpace(c.GuardianID) != "" {
		guardianParam = c.GuardianID
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO customers (id, full_name, phone, email, date_of_birth, emergency_contact_name, emergency_contact_phone, medical_notes, waiver_signed, waiver_signed_at, guardian_id, is_minor, photo_data, aadhaar_number, aadhaar_copy_data, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		c.ID, strings.TrimSpace(c.FullName), strings.TrimSpace(c.Phone), strings.TrimSpace(c.Email),
		c.DateOfBirth, c.EmergencyContactName, c.EmergencyContactPhone, c.MedicalNotes,
		boolToInt(c.WaiverSigned), c.WaiverSignedAt, guardianParam, boolToInt(c.IsMinor),
		c.PhotoData, strings.TrimSpace(c.AadhaarNumber), c.AadhaarCopyData, now, now,
	)
	if err != nil {
		return nil, err
	}
	return s.GetCustomer(ctx, c.ID)
}

func (s *SQLiteStore) UpdateCustomer(ctx context.Context, c models.Customer) (*models.Customer, error) {
	now := nowISO()
	if c.WaiverSigned && c.WaiverSignedAt == "" {
		c.WaiverSignedAt = now
	}
	var guardianParam interface{}
	if strings.TrimSpace(c.GuardianID) != "" {
		guardianParam = c.GuardianID
	}
	_, err := s.db.ExecContext(ctx,
		`UPDATE customers
		 SET full_name=?, phone=?, email=?, date_of_birth=?, emergency_contact_name=?, emergency_contact_phone=?,
		     medical_notes=?, waiver_signed=?, waiver_signed_at=?, guardian_id=?, is_minor=?, photo_data=?, aadhaar_number=?, aadhaar_copy_data=?, updated_at=?
		 WHERE id=?`,
		strings.TrimSpace(c.FullName), strings.TrimSpace(c.Phone), strings.TrimSpace(c.Email), c.DateOfBirth,
		c.EmergencyContactName, c.EmergencyContactPhone, c.MedicalNotes,
		boolToInt(c.WaiverSigned), c.WaiverSignedAt, guardianParam, boolToInt(c.IsMinor),
		c.PhotoData, strings.TrimSpace(c.AadhaarNumber), c.AadhaarCopyData, now, c.ID,
	)
	if err != nil {
		return nil, err
	}
	return s.GetCustomer(ctx, c.ID)
}

func (s *SQLiteStore) DeleteCustomer(ctx context.Context, id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return errors.New("customer id is required")
	}
	var inside int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM active_occupancy WHERE customer_id = ?`, id).Scan(&inside); err != nil {
		return err
	}
	if inside > 0 {
		return errors.New("cannot delete member while checked into a facility — check them out first")
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM customers WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *SQLiteStore) ListDependents(ctx context.Context, guardianID string) ([]models.Customer, error) {
	rows, err := s.db.QueryContext(ctx, customerSelectSQL+` WHERE c.guardian_id = ? ORDER BY c.created_at ASC`, guardianID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.Customer{}
	for rows.Next() {
		c, err := scanCustomerRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// --- Plans & Memberships ---

func (s *SQLiteStore) validateFacilityForPlan(ctx context.Context, zoneAccess string, requireOpen bool) error {
	zones, err := s.ListZones(ctx)
	if err != nil {
		return err
	}
	allExist, anyClosed, allOpen, msg := evaluateZoneAccessStatus(zoneAccess, zones)
	if !allExist || anyClosed {
		if msg == "" {
			msg = "linked facility is closed or removed"
		}
		return errors.New(msg)
	}
	if requireOpen && !allOpen {
		if msg == "" {
			msg = "not all linked facilities are open"
		}
		return errors.New(msg)
	}
	return nil
}

func (s *SQLiteStore) ListPlans(ctx context.Context, includeInactive bool) ([]models.MembershipPlan, error) {
	q := `SELECT id, name, description, zone_access, plan_type, duration_days, total_visits, price_cents, currency, active, created_at FROM membership_plans`
	if !includeInactive {
		q += ` WHERE active = 1`
	}
	q += ` ORDER BY price_cents ASC`
	rows, err := s.db.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.MembershipPlan{}
	for rows.Next() {
		var p models.MembershipPlan
		var activeInt int
		if err := rows.Scan(&p.ID, &p.Name, &p.Description, &p.ZoneAccess, &p.PlanType, &p.DurationDays, &p.TotalVisits, &p.PriceCents, &p.Currency, &activeInt, &p.CreatedAt); err != nil {
			return nil, err
		}
		p.Active = activeInt == 1
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if !includeInactive {
		zones, err := s.ListZones(ctx)
		if err == nil {
			filtered := out[:0]
			for _, p := range out {
				allExist, anyClosed, allOpen, _ := evaluateZoneAccessStatus(p.ZoneAccess, zones)
				if allExist && !anyClosed && allOpen {
					filtered = append(filtered, p)
				}
			}
			out = filtered
		}
	}
	return out, nil
}

func (s *SQLiteStore) CreatePlan(ctx context.Context, p models.MembershipPlan) (*models.MembershipPlan, error) {
	p.ZoneAccess = normalizeZoneAccess(p.ZoneAccess)
	if p.ZoneAccess == "" {
		return nil, errors.New("at least 1 linked facility (zone_access) is required")
	}
	if err := s.validateFacilityForPlan(ctx, p.ZoneAccess, false); err != nil {
		return nil, err
	}
	if p.ID == "" {
		p.ID = auth.NewID("plan")
	}
	if p.Currency == "" {
		if st, err := s.GetSettings(ctx); err == nil && st.CurrencyCode != "" {
			p.Currency = st.CurrencyCode
		} else {
			p.Currency = "INR"
		}
	}
	if p.DurationDays <= 0 {
		p.DurationDays = 30
	}
	p.Active = true
	p.CreatedAt = nowISO()
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO membership_plans (id, name, description, zone_access, plan_type, duration_days, total_visits, price_cents, currency, active, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 1, ?)`,
		p.ID, strings.TrimSpace(p.Name), strings.TrimSpace(p.Description), p.ZoneAccess, p.PlanType, p.DurationDays, p.TotalVisits, p.PriceCents, p.Currency, p.CreatedAt,
	)
	if err != nil {
		return nil, err
	}
	return &p, nil
}

func (s *SQLiteStore) UpdatePlan(ctx context.Context, p models.MembershipPlan) (*models.MembershipPlan, error) {
	p.ZoneAccess = normalizeZoneAccess(p.ZoneAccess)
	if p.ZoneAccess == "" {
		return nil, errors.New("at least 1 linked facility (zone_access) is required")
	}
	if p.Active {
		if err := s.validateFacilityForPlan(ctx, p.ZoneAccess, false); err != nil {
			return nil, err
		}
	}
	if p.DurationDays <= 0 {
		p.DurationDays = 30
	}
	if p.Currency == "" {
		if st, err := s.GetSettings(ctx); err == nil && st.CurrencyCode != "" {
			p.Currency = st.CurrencyCode
		} else {
			p.Currency = "INR"
		}
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE membership_plans
		 SET name=?, description=?, zone_access=?, plan_type=?, duration_days=?, total_visits=?, price_cents=?, currency=?, active=?
		 WHERE id=?`,
		strings.TrimSpace(p.Name), strings.TrimSpace(p.Description), p.ZoneAccess, p.PlanType,
		p.DurationDays, p.TotalVisits, p.PriceCents, p.Currency, boolToInt(p.Active), p.ID,
	)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, sql.ErrNoRows
	}
	plans, err := s.ListPlans(ctx, true)
	if err != nil {
		return nil, err
	}
	for i := range plans {
		if plans[i].ID == p.ID {
			return &plans[i], nil
		}
	}
	return nil, sql.ErrNoRows
}

func (s *SQLiteStore) UpdatePlanActive(ctx context.Context, id string, active bool) (*models.MembershipPlan, error) {
	if active {
		var zoneAccess string
		if err := s.db.QueryRowContext(ctx, `SELECT zone_access FROM membership_plans WHERE id=?`, id).Scan(&zoneAccess); err != nil {
			return nil, err
		}
		if err := s.validateFacilityForPlan(ctx, zoneAccess, false); err != nil {
			return nil, err
		}
	}
	res, err := s.db.ExecContext(ctx, `UPDATE membership_plans SET active=? WHERE id=?`, boolToInt(active), id)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, sql.ErrNoRows
	}
	plans, err := s.ListPlans(ctx, true)
	if err != nil {
		return nil, err
	}
	for i := range plans {
		if plans[i].ID == id {
			return &plans[i], nil
		}
	}
	return nil, sql.ErrNoRows
}

func (s *SQLiteStore) DeletePlan(ctx context.Context, id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return errors.New("plan id is required")
	}
	var count int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM memberships WHERE plan_id = ?`, id).Scan(&count); err != nil {
		return err
	}
	if count > 0 {
		return fmt.Errorf("cannot delete plan while %d issued membership pass(es) reference it — delete or reassign passes first", count)
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM membership_plans WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func resolveCashTenderedAndChange(method string, payableCents, tenderedCents int) (int, int, error) {
	if method != "cash" {
		return 0, 0, nil
	}
	if tenderedCents <= 0 {
		return payableCents, 0, nil
	}
	if tenderedCents < payableCents {
		return 0, 0, fmt.Errorf("cash received (%d) cannot be less than payable total (%d)", tenderedCents, payableCents)
	}
	return tenderedCents, tenderedCents - payableCents, nil
}

const membershipSelectSQL = `
SELECT m.id, m.customer_id, c.full_name, c.phone, c.email, c.is_minor, c.waiver_signed, c.medical_notes,
       m.plan_id, p.name, p.zone_access, p.plan_type,
       m.qr_token, m.status, m.start_date, m.end_date, m.remaining_visits,
       m.discount_percent, m.amount_paid_cents, m.cash_tendered_cents, m.cash_change_cents, m.payment_method, m.created_by, m.created_at, m.updated_at
FROM memberships m
JOIN customers c ON c.id = m.customer_id
JOIN membership_plans p ON p.id = m.plan_id
`

func scanMembershipRow(scanner interface{ Scan(...interface{}) error }) (models.Membership, error) {
	var m models.Membership
	var minorInt, waiverInt int
	err := scanner.Scan(
		&m.ID, &m.CustomerID, &m.CustomerName, &m.CustomerPhone, &m.CustomerEmail, &minorInt, &waiverInt, &m.MedicalNotes,
		&m.PlanID, &m.PlanName, &m.ZoneAccess, &m.PlanType,
		&m.QRToken, &m.Status, &m.StartDate, &m.EndDate, &m.RemainingVisits,
		&m.DiscountPercent, &m.AmountPaidCents, &m.CashTenderedCents, &m.CashChangeCents, &m.PaymentMethod, &m.CreatedBy, &m.CreatedAt, &m.UpdatedAt,
	)
	if err != nil {
		return m, err
	}
	m.CustomerIsMinor = minorInt == 1
	m.WaiverSigned = waiverInt == 1
	return m, nil
}

func (s *SQLiteStore) ListMemberships(ctx context.Context, customerID, status string) ([]models.Membership, error) {
	var clauses []string
	var args []interface{}
	if customerID != "" {
		clauses = append(clauses, "m.customer_id = ?")
		args = append(args, customerID)
	}
	if status != "" {
		clauses = append(clauses, "m.status = ?")
		args = append(args, status)
	}
	q := membershipSelectSQL
	if len(clauses) > 0 {
		q += " WHERE " + strings.Join(clauses, " AND ")
	}
	q += " ORDER BY m.created_at DESC"

	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.Membership{}
	for rows.Next() {
		m, err := scanMembershipRow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *SQLiteStore) GetMembershipByID(ctx context.Context, id string) (*models.Membership, error) {
	row := s.db.QueryRowContext(ctx, membershipSelectSQL+` WHERE m.id = ?`, id)
	m, err := scanMembershipRow(row)
	if err != nil {
		return nil, err
	}
	return &m, nil
}

func (s *SQLiteStore) GetMembershipByQR(ctx context.Context, qrToken string) (*models.Membership, error) {
	token := extractQRToken(qrToken)
	row := s.db.QueryRowContext(ctx, membershipSelectSQL+` WHERE UPPER(m.qr_token) = UPPER(?)`, token)
	m, err := scanMembershipRow(row)
	if err != nil {
		return nil, err
	}
	return &m, nil
}

func (s *SQLiteStore) CreateMembership(ctx context.Context, m models.Membership) (*models.Membership, error) {
	// Fetch plan defaults to populate dates, visits, and price automatically
	var plan models.MembershipPlan
	var activeInt int
	err := s.db.QueryRowContext(ctx,
		`SELECT id, name, description, zone_access, plan_type, duration_days, total_visits, price_cents, currency, active, created_at
		 FROM membership_plans WHERE id = ?`, m.PlanID,
	).Scan(&plan.ID, &plan.Name, &plan.Description, &plan.ZoneAccess, &plan.PlanType, &plan.DurationDays, &plan.TotalVisits, &plan.PriceCents, &plan.Currency, &activeInt, &plan.CreatedAt)
	if err != nil {
		return nil, fmt.Errorf("plan not found: %w", err)
	}
	if activeInt == 0 {
		return nil, errors.New("membership plan is disabled because its linked facility is closed or inactive")
	}
	if err := s.validateFacilityForPlan(ctx, plan.ZoneAccess, true); err != nil {
		return nil, err
	}

	nowTime := time.Now().UTC()
	now := nowTime.Format(time.RFC3339)
	if m.ID == "" {
		m.ID = auth.NewID("mem")
	}
	if m.QRToken == "" {
		m.QRToken = auth.NewQRToken()
	}
	if m.Status == "" {
		m.Status = "active"
	}
	if m.StartDate == "" {
		m.StartDate = now
	}
	if m.EndDate == "" {
		days := plan.DurationDays
		if days <= 0 {
			days = 30
		}
		m.EndDate = nowTime.AddDate(0, 0, days).Format(time.RFC3339)
	}
	if m.RemainingVisits == 0 {
		if plan.PlanType == "unlimited" {
			m.RemainingVisits = -1
		} else if plan.TotalVisits > 0 {
			m.RemainingVisits = plan.TotalVisits
		} else {
			m.RemainingVisits = 1
		}
	}
	if m.DiscountPercent < 0 {
		m.DiscountPercent = 0
	} else if m.DiscountPercent > 100 {
		m.DiscountPercent = 100
	}
	if m.AmountPaidCents == 0 {
		discCents := int(math.Round(float64(plan.PriceCents) * m.DiscountPercent / 100.0))
		m.AmountPaidCents = plan.PriceCents - discCents
		if m.AmountPaidCents < 0 {
			m.AmountPaidCents = 0
		}
	}
	if m.PaymentMethod == "" {
		m.PaymentMethod = "cash"
	}
	cashTend, cashChg, err := resolveCashTenderedAndChange(m.PaymentMethod, m.AmountPaidCents, m.CashTenderedCents)
	if err != nil {
		return nil, err
	}
	m.CashTenderedCents = cashTend
	m.CashChangeCents = cashChg

	_, err = s.db.ExecContext(ctx,
		`INSERT INTO memberships (id, customer_id, plan_id, qr_token, status, start_date, end_date, remaining_visits, discount_percent, amount_paid_cents, cash_tendered_cents, cash_change_cents, payment_method, created_by, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		m.ID, m.CustomerID, m.PlanID, m.QRToken, m.Status, m.StartDate, m.EndDate,
		m.RemainingVisits, m.DiscountPercent, m.AmountPaidCents, m.CashTenderedCents, m.CashChangeCents, m.PaymentMethod, m.CreatedBy, now, now,
	)
	if err != nil {
		return nil, err
	}
	createdMem, err := s.GetMembershipByID(ctx, m.ID)
	if err != nil {
		return nil, err
	}
	if createdMem.AmountPaidCents > 0 {
		kidsCnt := 0
		if createdMem.CustomerIsMinor {
			kidsCnt = 1
		}
		note := createdMem.PlanName
		if createdMem.DiscountPercent > 0 {
			note += fmt.Sprintf(" (%.0f%% discount)", createdMem.DiscountPercent)
		}
		_, _ = s.db.ExecContext(ctx,
			`INSERT INTO financial_transactions (id, bill_number, source, reference_id, customer_name, customer_phone, customer_email, zone_access, kids_count, amount_cents, cash_tendered_cents, cash_change_cents, currency, payment_method, notes, created_by, created_at)
			 VALUES (?, ?, 'membership', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			auth.NewID("fin"), createdMem.QRToken, createdMem.ID, createdMem.CustomerName, createdMem.CustomerPhone, createdMem.CustomerEmail,
			createdMem.ZoneAccess, kidsCnt, createdMem.AmountPaidCents, createdMem.CashTenderedCents, createdMem.CashChangeCents, plan.Currency, createdMem.PaymentMethod,
			note, createdMem.CreatedBy, now,
		)
	}
	return createdMem, nil
}

func (s *SQLiteStore) RenewMembership(ctx context.Context, id, newEndDate string, addVisits, amountCents, cashTenderedCents int, paymentMethod string) (*models.Membership, error) {
	now := nowISO()
	existing, err := s.GetMembershipByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if existing.Status == "disabled" {
		return nil, errors.New("cannot renew disabled membership: linked facility is closed or removed")
	}
	if err := s.validateFacilityForPlan(ctx, existing.ZoneAccess, true); err != nil {
		return nil, err
	}
	cashTend, cashChg, err := resolveCashTenderedAndChange(paymentMethod, amountCents, cashTenderedCents)
	if err != nil {
		return nil, err
	}
	newVisits := existing.RemainingVisits
	if existing.RemainingVisits >= 0 && addVisits > 0 {
		newVisits += addVisits
	}
	if newEndDate == "" {
		newEndDate = time.Now().UTC().AddDate(0, 0, 30).Format(time.RFC3339)
	}
	_, err = s.db.ExecContext(ctx,
		`UPDATE memberships SET status='active', end_date=?, remaining_visits=?, amount_paid_cents=amount_paid_cents+?, cash_tendered_cents=?, cash_change_cents=?, payment_method=?, updated_at=? WHERE id=?`,
		newEndDate, newVisits, amountCents, cashTend, cashChg, paymentMethod, now, id,
	)
	if err != nil {
		return nil, err
	}
	renewed, err := s.GetMembershipByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if amountCents > 0 {
		st, _ := s.GetSettings(ctx)
		cur := "INR"
		if st != nil && st.CurrencyCode != "" {
			cur = st.CurrencyCode
		}
		kidsCnt := 0
		if renewed.CustomerIsMinor {
			kidsCnt = 1
		}
		_, _ = s.db.ExecContext(ctx,
			`INSERT INTO financial_transactions (id, bill_number, source, reference_id, customer_name, customer_phone, customer_email, zone_access, kids_count, amount_cents, cash_tendered_cents, cash_change_cents, currency, payment_method, notes, created_by, created_at)
			 VALUES (?, ?, 'membership_renewal', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			auth.NewID("fin"), renewed.QRToken, renewed.ID, renewed.CustomerName, renewed.CustomerPhone, renewed.CustomerEmail,
			renewed.ZoneAccess, kidsCnt, amountCents, cashTend, cashChg, cur, paymentMethod,
			"Renewal: "+renewed.PlanName, renewed.CreatedBy, now,
		)
	}
	return renewed, nil
}

func (s *SQLiteStore) UpdateMembershipStatus(ctx context.Context, id, status string) (*models.Membership, error) {
	_, err := s.db.ExecContext(ctx, `UPDATE memberships SET status=?, updated_at=? WHERE id=?`, status, nowISO(), id)
	if err != nil {
		return nil, err
	}
	return s.GetMembershipByID(ctx, id)
}

func (s *SQLiteStore) DeleteMembership(ctx context.Context, id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return errors.New("membership id is required")
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM memberships WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// extractQRToken extracts a PA-... token whether scanned as raw text or inside a mobile pass URL (?qr=PA-...).
func extractQRToken(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if strings.Contains(trimmed, "qr=") {
		if u, err := url.Parse(trimmed); err == nil {
			if q := u.Query().Get("qr"); q != "" {
				return strings.TrimSpace(strings.ToUpper(q))
			}
		}
		if idx := strings.Index(trimmed, "qr="); idx >= 0 {
			part := trimmed[idx+3:]
			if amp := strings.Index(part, "&"); amp >= 0 {
				part = part[:amp]
			}
			return strings.TrimSpace(strings.ToUpper(part))
		}
	}
	return strings.ToUpper(trimmed)
}

// --- QR Access & Occupancy ---

func (s *SQLiteStore) ProcessQRScan(ctx context.Context, req models.ScanRequest, staffUsername string) (*models.ScanResponse, error) {
	token := extractQRToken(req.QRToken)
	if token == "" {
		return nil, errors.New("qr_token is required")
	}
	if req.ZoneID == "" {
		req.ZoneID = "swimming_pool"
	}
	if req.Action == "" {
		req.Action = "auto"
	}
	if req.ScannerMode == "" {
		req.ScannerMode = "usb_scanner"
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	var zone models.Zone
	err = tx.QueryRowContext(ctx,
		`SELECT z.id, z.name, z.max_capacity,
		        (SELECT COUNT(*) FROM active_occupancy ao WHERE ao.zone_id = z.id),
		        z.status
		 FROM zones z WHERE z.id = ?`, req.ZoneID,
	).Scan(&zone.ID, &zone.Name, &zone.MaxCapacity, &zone.CurrentOccupancy, &zone.Status)
	if err != nil {
		return nil, fmt.Errorf("invalid zone: %w", err)
	}

	nowTime := time.Now().UTC()
	now := nowTime.Format(time.RFC3339)

	logDenied := func(memID, custID, reason string, mem *models.Membership, cust *models.Customer) (*models.ScanResponse, error) {
		logID := auth.NewID("alog")
		var memParam, custParam interface{}
		if memID != "" {
			memParam = memID
		}
		if custID != "" {
			custParam = custID
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO access_logs (id, membership_id, customer_id, qr_token, zone_id, action, status, reason, scanner_mode, scanned_by, created_at)
			 VALUES (?, ?, ?, ?, ?, 'denied', 'denied', ?, ?, ?, ?)`,
			logID, memParam, custParam, token, zone.ID, reason, req.ScannerMode, staffUsername, now,
		); err != nil {
			return nil, err
		}
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		return &models.ScanResponse{
			Allowed:          false,
			ActionTaken:      "denied",
			Message:          reason,
			ZoneID:           zone.ID,
			ZoneName:         zone.Name,
			CurrentOccupancy: zone.CurrentOccupancy,
			MaxCapacity:      zone.MaxCapacity,
			Membership:       mem,
			Customer:         cust,
			AccessLog: &models.AccessLog{
				ID: logID, MembershipID: memID, CustomerID: custID, QRToken: token,
				ZoneID: zone.ID, ZoneName: zone.Name, Action: "denied", Status: "denied",
				Reason: reason, ScannerMode: req.ScannerMode, ScannedBy: staffUsername, CreatedAt: now,
			},
		}, nil
	}

	// Look up membership
	row := tx.QueryRowContext(ctx, membershipSelectSQL+` WHERE UPPER(m.qr_token) = UPPER(?)`, token)
	m, err := scanMembershipRow(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return logDenied("", "", "Unknown QR pass — not found in system", nil, nil)
		}
		return nil, err
	}

	// Fetch full customer record
	custRow := tx.QueryRowContext(ctx, customerSelectSQL+` WHERE c.id = ?`, m.CustomerID)
	cust, err := scanCustomerRow(custRow)
	if err != nil {
		return nil, err
	}

	// Check if currently inside this zone
	var insideCount int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM active_occupancy WHERE customer_id = ? AND zone_id = ?`, m.CustomerID, zone.ID).Scan(&insideCount); err != nil {
		return nil, err
	}
	isInside := insideCount > 0

	// Handle Check-Out
	if req.Action == "check_out" || (req.Action == "auto" && isInside) {
		if !isInside {
			return logDenied(m.ID, m.CustomerID, "Member is not currently checked into "+zone.Name, &m, &cust)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM active_occupancy WHERE customer_id = ? AND zone_id = ?`, m.CustomerID, zone.ID); err != nil {
			return nil, err
		}
		logID := auth.NewID("alog")
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO access_logs (id, membership_id, customer_id, qr_token, zone_id, action, status, reason, scanner_mode, scanned_by, created_at)
			 VALUES (?, ?, ?, ?, ?, 'check_out', 'granted', 'Exited zone', ?, ?, ?)`,
			logID, m.ID, m.CustomerID, token, zone.ID, req.ScannerMode, staffUsername, now,
		); err != nil {
			return nil, err
		}
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		occ := zone.CurrentOccupancy - 1
		if occ < 0 {
			occ = 0
		}
		return &models.ScanResponse{
			Allowed:          true,
			ActionTaken:      "check_out",
			Message:          fmt.Sprintf("Checked OUT of %s — Goodbye, %s!", zone.Name, cust.FullName),
			ZoneID:           zone.ID,
			ZoneName:         zone.Name,
			CurrentOccupancy: occ,
			MaxCapacity:      zone.MaxCapacity,
			Membership:       &m,
			Customer:         &cust,
			AccessLog: &models.AccessLog{
				ID: logID, MembershipID: m.ID, CustomerID: m.CustomerID, CustomerName: cust.FullName,
				PlanName: m.PlanName, QRToken: token, ZoneID: zone.ID, ZoneName: zone.Name,
				Action: "check_out", Status: "granted", Reason: "Exited zone",
				ScannerMode: req.ScannerMode, ScannedBy: staffUsername, CreatedAt: now,
			},
		}, nil
	}

	// Handle Check-In validation rules
	if zone.Status != "open" {
		return logDenied(m.ID, m.CustomerID, fmt.Sprintf("%s is currently marked '%s'", zone.Name, zone.Status), &m, &cust)
	}
	if m.Status != "active" {
		return logDenied(m.ID, m.CustomerID, fmt.Sprintf("Membership is %s", m.Status), &m, &cust)
	}
	if endTime, err := time.Parse(time.RFC3339, m.EndDate); err == nil && nowTime.After(endTime) {
		_, _ = tx.ExecContext(ctx, `UPDATE memberships SET status='expired', updated_at=? WHERE id=?`, now, m.ID)
		m.Status = "expired"
		return logDenied(m.ID, m.CustomerID, "Membership expired on "+endTime.Format("2006-01-02"), &m, &cust)
	}
	if !zoneAccessMatchesZone(m.ZoneAccess, zone.ID) {
		return logDenied(m.ID, m.CustomerID, fmt.Sprintf("Pass (%s) does not allow access to %s", m.PlanName, zone.Name), &m, &cust)
	}
	if !cust.WaiverSigned {
		return logDenied(m.ID, m.CustomerID, "Safety/liability waiver not signed for "+cust.FullName, &m, &cust)
	}
	if m.RemainingVisits == 0 {
		return logDenied(m.ID, m.CustomerID, "0 visits remaining on this pass — please renew", &m, &cust)
	}
	if zone.CurrentOccupancy >= zone.MaxCapacity {
		return logDenied(m.ID, m.CustomerID, fmt.Sprintf("%s is at maximum capacity (%d/%d)", zone.Name, zone.CurrentOccupancy, zone.MaxCapacity), &m, &cust)
	}
	if isInside {
		return logDenied(m.ID, m.CustomerID, cust.FullName+" is already checked into "+zone.Name, &m, &cust)
	}

	// Deduct visit if visit-pack/day-pass
	if m.RemainingVisits > 0 {
		m.RemainingVisits--
		if _, err := tx.ExecContext(ctx, `UPDATE memberships SET remaining_visits=?, updated_at=? WHERE id=?`, m.RemainingVisits, now, m.ID); err != nil {
			return nil, err
		}
	}

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO active_occupancy (customer_id, zone_id, membership_id, checked_in_at, checked_in_by) VALUES (?, ?, ?, ?, ?)`,
		m.CustomerID, zone.ID, m.ID, now, staffUsername,
	); err != nil {
		return nil, err
	}

	logID := auth.NewID("alog")
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO access_logs (id, membership_id, customer_id, qr_token, zone_id, action, status, reason, scanner_mode, scanned_by, created_at)
		 VALUES (?, ?, ?, ?, ?, 'check_in', 'granted', 'Entry approved', ?, ?, ?)`,
		logID, m.ID, m.CustomerID, token, zone.ID, req.ScannerMode, staffUsername, now,
	); err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}

	return &models.ScanResponse{
		Allowed:          true,
		ActionTaken:      "check_in",
		Message:          fmt.Sprintf("Welcome %s! Checked IN to %s", cust.FullName, zone.Name),
		ZoneID:           zone.ID,
		ZoneName:         zone.Name,
		CurrentOccupancy: zone.CurrentOccupancy + 1,
		MaxCapacity:      zone.MaxCapacity,
		Membership:       &m,
		Customer:         &cust,
		AccessLog: &models.AccessLog{
			ID: logID, MembershipID: m.ID, CustomerID: m.CustomerID, CustomerName: cust.FullName,
			PlanName: m.PlanName, QRToken: token, ZoneID: zone.ID, ZoneName: zone.Name,
			Action: "check_in", Status: "granted", Reason: "Entry approved",
			ScannerMode: req.ScannerMode, ScannedBy: staffUsername, CreatedAt: now,
		},
	}, nil
}

func (s *SQLiteStore) ForceCheckOut(ctx context.Context, customerID, zoneID, staffUsername string) error {
	now := nowISO()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var memID, qrToken string
	err = tx.QueryRowContext(ctx,
		`SELECT ao.membership_id, m.qr_token
		 FROM active_occupancy ao
		 JOIN memberships m ON m.id = ao.membership_id
		 WHERE ao.customer_id = ? AND ao.zone_id = ?`, customerID, zoneID,
	).Scan(&memID, &qrToken)
	if err != nil {
		return err
	}

	if _, err := tx.ExecContext(ctx, `DELETE FROM active_occupancy WHERE customer_id = ? AND zone_id = ?`, customerID, zoneID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO access_logs (id, membership_id, customer_id, qr_token, zone_id, action, status, reason, scanner_mode, scanned_by, created_at)
		 VALUES (?, ?, ?, ?, ?, 'check_out', 'granted', 'Front desk manual check-out', 'desktop', ?, ?)`,
		auth.NewID("alog"), memID, customerID, qrToken, zoneID, staffUsername, now,
	); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *SQLiteStore) ListActiveOccupants(ctx context.Context, zoneID string) ([]models.ActiveOccupant, error) {
	q := `
	SELECT ao.customer_id, c.full_name, c.phone, c.is_minor, c.medical_notes,
	       ao.zone_id, z.name, ao.membership_id, m.qr_token, ao.checked_in_at, ao.checked_in_by
	FROM active_occupancy ao
	JOIN customers c ON c.id = ao.customer_id
	JOIN zones z ON z.id = ao.zone_id
	JOIN memberships m ON m.id = ao.membership_id
	`
	var args []interface{}
	if zoneID != "" {
		q += " WHERE ao.zone_id = ?"
		args = append(args, zoneID)
	}
	q += " ORDER BY ao.checked_in_at DESC"
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []models.ActiveOccupant{}
	for rows.Next() {
		var o models.ActiveOccupant
		var minorInt int
		if err := rows.Scan(&o.CustomerID, &o.CustomerName, &o.Phone, &minorInt, &o.MedicalNotes,
			&o.ZoneID, &o.ZoneName, &o.MembershipID, &o.QRToken, &o.CheckedInAt, &o.CheckedInBy); err != nil {
			return nil, err
		}
		o.IsMinor = minorInt == 1
		out = append(out, o)
	}
	return out, rows.Err()
}

func (s *SQLiteStore) ListAccessLogs(ctx context.Context, zoneID string, limit int) ([]models.AccessLog, error) {
	if limit <= 0 {
		limit = 50
	}
	q := `
	SELECT l.id, COALESCE(l.membership_id,''), COALESCE(l.customer_id,''), COALESCE(c.full_name,'Unknown'),
	       COALESCE(p.name,''), l.qr_token, l.zone_id, COALESCE(z.name, l.zone_id),
	       l.action, l.status, l.reason, l.scanner_mode, l.scanned_by, l.created_at
	FROM access_logs l
	LEFT JOIN customers c ON c.id = l.customer_id
	LEFT JOIN memberships m ON m.id = l.membership_id
	LEFT JOIN membership_plans p ON p.id = m.plan_id
	LEFT JOIN zones z ON z.id = l.zone_id
	`
	var args []interface{}
	if zoneID != "" {
		q += " WHERE l.zone_id = ?"
		args = append(args, zoneID)
	}
	q += " ORDER BY l.created_at DESC LIMIT ?"
	args = append(args, limit)

	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.AccessLog{}
	for rows.Next() {
		var l models.AccessLog
		if err := rows.Scan(&l.ID, &l.MembershipID, &l.CustomerID, &l.CustomerName, &l.PlanName,
			&l.QRToken, &l.ZoneID, &l.ZoneName, &l.Action, &l.Status, &l.Reason, &l.ScannerMode, &l.ScannedBy, &l.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// --- Maintenance Tasks & Logs ---

func (s *SQLiteStore) ListMaintenanceTasks(ctx context.Context, zoneID, status string) ([]models.MaintenanceTask, error) {
	q := `
	SELECT t.id, t.zone_id, z.name, t.title, t.category, t.description, t.priority, t.status,
	       COALESCE(t.assigned_to,''), COALESCE(e.full_name,'Unassigned'), t.due_at, t.completed_at, t.created_by, t.created_at, t.updated_at
	FROM maintenance_tasks t
	JOIN zones z ON z.id = t.zone_id
	LEFT JOIN employees e ON e.id = t.assigned_to
	`
	var clauses []string
	var args []interface{}
	if zoneID != "" {
		clauses = append(clauses, "t.zone_id = ?")
		args = append(args, zoneID)
	}
	if status != "" {
		clauses = append(clauses, "t.status = ?")
		args = append(args, status)
	}
	if len(clauses) > 0 {
		q += " WHERE " + strings.Join(clauses, " AND ")
	}
	q += " ORDER BY CASE t.status WHEN 'overdue' THEN 1 WHEN 'pending' THEN 2 WHEN 'in_progress' THEN 3 ELSE 4 END, t.due_at ASC"

	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.MaintenanceTask{}
	for rows.Next() {
		var t models.MaintenanceTask
		if err := rows.Scan(&t.ID, &t.ZoneID, &t.ZoneName, &t.Title, &t.Category, &t.Description,
			&t.Priority, &t.Status, &t.AssignedTo, &t.AssignedName, &t.DueAt, &t.CompletedAt, &t.CreatedBy, &t.CreatedAt, &t.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *SQLiteStore) CreateMaintenanceTask(ctx context.Context, t models.MaintenanceTask) (*models.MaintenanceTask, error) {
	now := nowISO()
	if t.ID == "" {
		t.ID = auth.NewID("task")
	}
	if t.Priority == "" {
		t.Priority = "medium"
	}
	if t.Status == "" {
		t.Status = "pending"
	}
	if t.DueAt == "" {
		t.DueAt = time.Now().UTC().Add(4 * time.Hour).Format(time.RFC3339)
	}
	t.CreatedAt = now
	t.UpdatedAt = now
	var assignedParam interface{}
	if strings.TrimSpace(t.AssignedTo) != "" {
		assignedParam = t.AssignedTo
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO maintenance_tasks (id, zone_id, title, category, description, priority, status, assigned_to, due_at, completed_at, created_by, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, '', ?, ?, ?)`,
		t.ID, t.ZoneID, t.Title, t.Category, t.Description, t.Priority, t.Status, assignedParam, t.DueAt, t.CreatedBy, now, now,
	)
	if err != nil {
		return nil, err
	}
	tasks, err := s.ListMaintenanceTasks(ctx, "", "")
	if err != nil {
		return nil, err
	}
	for i := range tasks {
		if tasks[i].ID == t.ID {
			return &tasks[i], nil
		}
	}
	return &t, nil
}

func (s *SQLiteStore) UpdateMaintenanceTaskStatus(ctx context.Context, id, status string) (*models.MaintenanceTask, error) {
	now := nowISO()
	completedAt := ""
	if status == "completed" {
		completedAt = now
	}
	_, err := s.db.ExecContext(ctx, `UPDATE maintenance_tasks SET status=?, completed_at=?, updated_at=? WHERE id=?`, status, completedAt, now, id)
	if err != nil {
		return nil, err
	}
	tasks, err := s.ListMaintenanceTasks(ctx, "", "")
	if err != nil {
		return nil, err
	}
	for i := range tasks {
		if tasks[i].ID == id {
			return &tasks[i], nil
		}
	}
	return nil, sql.ErrNoRows
}

func (s *SQLiteStore) ListMaintenanceLogs(ctx context.Context, zoneID string, limit int) ([]models.MaintenanceLog, error) {
	if limit <= 0 {
		limit = 50
	}
	q := `
	SELECT l.id, COALESCE(l.task_id,''), l.zone_id, z.name, COALESCE(l.employee_id,''), l.employee_name,
	       l.log_type, l.chlorine_ppm, l.ph_level, l.water_temp_c, l.safety_status, l.notes, l.created_at
	FROM maintenance_logs l
	JOIN zones z ON z.id = l.zone_id
	`
	var args []interface{}
	if zoneID != "" {
		q += " WHERE l.zone_id = ?"
		args = append(args, zoneID)
	}
	q += " ORDER BY l.created_at DESC LIMIT ?"
	args = append(args, limit)

	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.MaintenanceLog{}
	for rows.Next() {
		var l models.MaintenanceLog
		var cl, ph, temp sql.NullFloat64
		if err := rows.Scan(&l.ID, &l.TaskID, &l.ZoneID, &l.ZoneName, &l.EmployeeID, &l.EmployeeName,
			&l.LogType, &cl, &ph, &temp, &l.SafetyStatus, &l.Notes, &l.CreatedAt); err != nil {
			return nil, err
		}
		if cl.Valid {
			v := cl.Float64
			l.ChlorinePPM = &v
		}
		if ph.Valid {
			v := ph.Float64
			l.PHLevel = &v
		}
		if temp.Valid {
			v := temp.Float64
			l.WaterTempC = &v
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

func evaluateWaterSafety(cl, ph *float64) string {
	status := "ok"
	if cl != nil {
		if *cl < 0.5 || *cl > 5.0 {
			return "critical"
		}
		if *cl < 1.0 || *cl > 3.0 {
			status = "attention"
		}
	}
	if ph != nil {
		if *ph < 7.0 || *ph > 8.0 {
			return "critical"
		}
		if *ph < 7.2 || *ph > 7.8 {
			status = "attention"
		}
	}
	return status
}

func (s *SQLiteStore) CreateMaintenanceLog(ctx context.Context, l models.MaintenanceLog) (*models.MaintenanceLog, error) {
	now := nowISO()
	if l.ID == "" {
		l.ID = auth.NewID("mlog")
	}
	l.CreatedAt = now
	if l.LogType == "pool_water_check" && l.SafetyStatus == "" {
		l.SafetyStatus = evaluateWaterSafety(l.ChlorinePPM, l.PHLevel)
	}
	if l.SafetyStatus == "" {
		l.SafetyStatus = "ok"
	}

	var taskParam, empParam interface{}
	if strings.TrimSpace(l.TaskID) != "" {
		taskParam = l.TaskID
	}
	if strings.TrimSpace(l.EmployeeID) != "" {
		empParam = l.EmployeeID
	}

	_, err := s.db.ExecContext(ctx,
		`INSERT INTO maintenance_logs (id, task_id, zone_id, employee_id, employee_name, log_type, chlorine_ppm, ph_level, water_temp_c, safety_status, notes, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		l.ID, taskParam, l.ZoneID, empParam, l.EmployeeName, l.LogType,
		l.ChlorinePPM, l.PHLevel, l.WaterTempC, l.SafetyStatus, l.Notes, now,
	)
	if err != nil {
		return nil, err
	}

	if l.TaskID != "" {
		_, _ = s.db.ExecContext(ctx, `UPDATE maintenance_tasks SET status='completed', completed_at=?, updated_at=? WHERE id=?`, now, now, l.TaskID)
	}
	return &l, nil
}

// --- Dashboard & Mobile Portal ---

func (s *SQLiteStore) GetDashboardSummary(ctx context.Context) (*models.DashboardSummary, error) {
	zones, err := s.ListZones(ctx)
	if err != nil {
		return nil, err
	}
	var totalCust, activeMem, todayCheckIns, todayWalkIns, pendingTasks int
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM customers`).Scan(&totalCust)
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM memberships WHERE status = 'active'`).Scan(&activeMem)
	todayPrefix := time.Now().UTC().Format("2006-01-02") + "%"
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM access_logs WHERE action = 'check_in' AND status = 'granted' AND created_at LIKE ?`, todayPrefix).Scan(&todayCheckIns)
	_ = s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(kids_count + adults_count), 0) FROM walkin_entries WHERE checked_in_at LIKE ?`, todayPrefix).Scan(&todayWalkIns)
	todayCheckIns += todayWalkIns
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM maintenance_tasks WHERE status IN ('pending','in_progress','overdue')`).Scan(&pendingTasks)

	poolLogs, err := s.ListMaintenanceLogs(ctx, "swimming_pool", 1)
	if err != nil {
		return nil, err
	}
	var latestPool *models.MaintenanceLog
	if len(poolLogs) > 0 {
		latestPool = &poolLogs[0]
	}

	recentLogs, err := s.ListAccessLogs(ctx, "", 12)
	if err != nil {
		return nil, err
	}
	occupants, err := s.ListActiveOccupants(ctx, "")
	if err != nil {
		return nil, err
	}

	return &models.DashboardSummary{
		Zones:             zones,
		TotalCustomers:    totalCust,
		ActiveMemberships: activeMem,
		TodayCheckIns:     todayCheckIns,
		PendingMaintTasks: pendingTasks,
		LatestPoolLog:     latestPool,
		RecentAccessLogs:  recentLogs,
		ActiveOccupants:   occupants,
	}, nil
}

func (s *SQLiteStore) buildMobilePass(ctx context.Context, cust *models.Customer) (*models.MobilePassResponse, error) {
	memberships, err := s.ListMemberships(ctx, cust.ID, "")
	if err != nil {
		return nil, err
	}
	dependents, err := s.ListDependents(ctx, cust.ID)
	if err != nil {
		return nil, err
	}
	// Include dependent memberships so parents see their kids' QR passes in one mobile view!
	for _, dep := range dependents {
		depMems, err := s.ListMemberships(ctx, dep.ID, "")
		if err == nil {
			memberships = append(memberships, depMems...)
		}
	}
	zones, err := s.ListZones(ctx)
	if err != nil {
		return nil, err
	}
	poolLogs, _ := s.ListMaintenanceLogs(ctx, "swimming_pool", 1)
	var latestPool *models.MaintenanceLog
	if len(poolLogs) > 0 {
		latestPool = &poolLogs[0]
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT l.id, COALESCE(l.membership_id,''), COALESCE(l.customer_id,''), COALESCE(c.full_name,''),
		        COALESCE(p.name,''), l.qr_token, l.zone_id, COALESCE(z.name, l.zone_id),
		        l.action, l.status, l.reason, l.scanner_mode, l.scanned_by, l.created_at
		 FROM access_logs l
		 LEFT JOIN customers c ON c.id = l.customer_id
		 LEFT JOIN memberships m ON m.id = l.membership_id
		 LEFT JOIN membership_plans p ON p.id = m.plan_id
		 LEFT JOIN zones z ON z.id = l.zone_id
		 WHERE l.customer_id = ?
		 ORDER BY l.created_at DESC LIMIT 10`, cust.ID)
	recent := []models.AccessLog{}
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var l models.AccessLog
			if err := rows.Scan(&l.ID, &l.MembershipID, &l.CustomerID, &l.CustomerName, &l.PlanName,
				&l.QRToken, &l.ZoneID, &l.ZoneName, &l.Action, &l.Status, &l.Reason, &l.ScannerMode, &l.ScannedBy, &l.CreatedAt); err == nil {
				recent = append(recent, l)
			}
		}
	}

	return &models.MobilePassResponse{
		Customer:       *cust,
		Memberships:    memberships,
		Dependents:     dependents,
		Zones:          zones,
		LatestPoolLog:  latestPool,
		RecentCheckIns: recent,
	}, nil
}

func (s *SQLiteStore) GetMobilePassByQR(ctx context.Context, qrToken string) (*models.MobilePassResponse, error) {
	m, err := s.GetMembershipByQR(ctx, qrToken)
	if err != nil {
		return nil, err
	}
	cust, err := s.GetCustomer(ctx, m.CustomerID)
	if err != nil {
		return nil, err
	}
	return s.buildMobilePass(ctx, cust)
}

func (s *SQLiteStore) GetMobilePassByPhone(ctx context.Context, phone string) (*models.MobilePassResponse, error) {
	cust, err := s.GetCustomerByPhone(ctx, phone)
	if err != nil {
		return nil, err
	}
	return s.buildMobilePass(ctx, cust)
}

func (s *SQLiteStore) GetSettings(ctx context.Context) (*models.ArenaSettings, error) {
	var st models.ArenaSettings
	var emailEnabledInt, custEmailInt int
	var partyPkgsJSON string
	err := s.db.QueryRowContext(ctx,
		`SELECT arena_name, arena_address, arena_phone, arena_email, currency_code, currency_symbol,
		        walkin_pool_price_cents, walkin_kids_price_cents, walkin_both_price_cents,
		        party_both_price_cents, party_packages_json,
		        customer_email_enabled, audit_email_enabled, audit_email_to, audit_email_frequency,
		        smtp_host, smtp_port, smtp_username, smtp_password, smtp_from,
		        last_audit_export_at, last_audit_email_sent_at, last_audit_email_status, updated_at
		 FROM arena_settings WHERE id = 1`,
	).Scan(
		&st.ArenaName, &st.ArenaAddress, &st.ArenaPhone, &st.ArenaEmail, &st.CurrencyCode, &st.CurrencySymbol,
		&st.WalkInPoolPriceCents, &st.WalkInKidsPriceCents, &st.WalkInBothPriceCents,
		&st.PartyBothPriceCents, &partyPkgsJSON,
		&custEmailInt, &emailEnabledInt, &st.AuditEmailTo, &st.AuditEmailFrequency,
		&st.SMTPHost, &st.SMTPPort, &st.SMTPUsername, &st.SMTPPassword, &st.SMTPFrom,
		&st.LastAuditExportAt, &st.LastAuditEmailSentAt, &st.LastAuditEmailStatus, &st.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return &models.ArenaSettings{
				ArenaName:            "PlayArena Center",
				ArenaAddress:         "123 Sports Complex Road",
				ArenaPhone:           "+91 98765 43210",
				CurrencyCode:         "INR",
				CurrencySymbol:       "₹",
				WalkInPoolPriceCents: 29900,
				WalkInKidsPriceCents: 24900,
				WalkInBothPriceCents: 44900,
				PartyBothPriceCents:  899900,
				PartyPackages:        []models.PartyPackageRule{},
				CustomerEmailEnabled: true,
				AuditEmailFrequency:  "weekly",
				SMTPPort:             587,
				UpdatedAt:            nowISO(),
			}, nil
		}
		return nil, err
	}
	st.CustomerEmailEnabled = custEmailInt == 1
	st.AuditEmailEnabled = emailEnabledInt == 1
	st.SMTPPasswordSet = strings.TrimSpace(st.SMTPPassword) != ""
	if st.PartyBothPriceCents <= 0 {
		st.PartyBothPriceCents = 899900
	}
	_ = json.Unmarshal([]byte(partyPkgsJSON), &st.PartyPackages)
	if st.PartyPackages == nil {
		st.PartyPackages = []models.PartyPackageRule{}
	}
	if st.AuditEmailFrequency == "" {
		st.AuditEmailFrequency = "weekly"
	}
	st.ApplySMTPProviderDefaults()
	if st.SMTPPort <= 0 {
		st.SMTPPort = 587
	}
	return &st, nil
}

func (s *SQLiteStore) UpdateSettings(ctx context.Context, st models.ArenaSettings) (*models.ArenaSettings, error) {
	if strings.TrimSpace(st.ArenaName) == "" {
		st.ArenaName = "PlayArena Center"
	}
	st.ArenaAddress = strings.TrimSpace(st.ArenaAddress)
	st.ArenaPhone = strings.TrimSpace(st.ArenaPhone)
	st.ArenaEmail = strings.TrimSpace(st.ArenaEmail)
	st.CurrencyCode = strings.ToUpper(strings.TrimSpace(st.CurrencyCode))
	if st.CurrencyCode == "" {
		st.CurrencyCode = "INR"
	}
	st.CurrencySymbol = strings.TrimSpace(st.CurrencySymbol)
	if st.CurrencySymbol == "" {
		st.CurrencySymbol = "₹"
	}
	existing, _ := s.GetSettings(ctx)
	if st.WalkInPoolPriceCents <= 0 && existing != nil {
		st.WalkInPoolPriceCents = existing.WalkInPoolPriceCents
	}
	if st.WalkInKidsPriceCents <= 0 && existing != nil {
		st.WalkInKidsPriceCents = existing.WalkInKidsPriceCents
	}
	if st.WalkInBothPriceCents <= 0 && existing != nil {
		st.WalkInBothPriceCents = existing.WalkInBothPriceCents
	}
	if st.PartyBothPriceCents <= 0 && existing != nil {
		st.PartyBothPriceCents = existing.PartyBothPriceCents
	}
	if st.PartyBothPriceCents <= 0 {
		st.PartyBothPriceCents = 899900
	}
	if st.PartyPackages == nil {
		if existing != nil && existing.PartyPackages != nil {
			st.PartyPackages = existing.PartyPackages
		} else {
			st.PartyPackages = []models.PartyPackageRule{}
		}
	}
	cleanPkgs := make([]models.PartyPackageRule, 0, len(st.PartyPackages))
	for _, pkg := range st.PartyPackages {
		if pkg.PriceCents <= 0 || len(pkg.ZoneIDs) == 0 {
			continue
		}
		if strings.TrimSpace(pkg.ID) == "" {
			pkg.ID = auth.NewID("ppkg")
		}
		pkg.Name = strings.TrimSpace(pkg.Name)
		sort.Strings(pkg.ZoneIDs)
		if pkg.Name == "" {
			pkg.Name = strings.Join(pkg.ZoneIDs, " + ")
		}
		cleanPkgs = append(cleanPkgs, pkg)
	}
	st.PartyPackages = cleanPkgs
	partyPkgsBytes, _ := json.Marshal(st.PartyPackages)
	st.AuditEmailTo = strings.TrimSpace(st.AuditEmailTo)
	st.AuditEmailFrequency = strings.ToLower(strings.TrimSpace(st.AuditEmailFrequency))
	switch st.AuditEmailFrequency {
	case "daily", "weekly", "monthly":
	default:
		if existing != nil && existing.AuditEmailFrequency != "" {
			st.AuditEmailFrequency = existing.AuditEmailFrequency
		} else {
			st.AuditEmailFrequency = "weekly"
		}
	}
	st.SMTPHost = strings.TrimSpace(st.SMTPHost)
	if st.SMTPPort <= 0 {
		if existing != nil && existing.SMTPPort > 0 {
			st.SMTPPort = existing.SMTPPort
		} else {
			st.SMTPPort = 587
		}
	}
	st.SMTPUsername = strings.TrimSpace(st.SMTPUsername)
	st.SMTPFrom = strings.TrimSpace(st.SMTPFrom)
	if strings.TrimSpace(st.SMTPPassword) == "" && existing != nil {
		st.SMTPPassword = existing.SMTPPassword
	}
	st.ApplySMTPProviderDefaults()
	if existing != nil {
		st.LastAuditExportAt = existing.LastAuditExportAt
		st.LastAuditEmailSentAt = existing.LastAuditEmailSentAt
		st.LastAuditEmailStatus = existing.LastAuditEmailStatus
	}
	st.UpdatedAt = nowISO()

	_, err := s.db.ExecContext(ctx,
		`INSERT INTO arena_settings (
		   id, arena_name, arena_address, arena_phone, arena_email, currency_code, currency_symbol,
		   walkin_pool_price_cents, walkin_kids_price_cents, walkin_both_price_cents,
		   party_both_price_cents, party_packages_json,
		   customer_email_enabled, audit_email_enabled, audit_email_to, audit_email_frequency,
		   smtp_host, smtp_port, smtp_username, smtp_password, smtp_from,
		   last_audit_export_at, last_audit_email_sent_at, last_audit_email_status, updated_at
		 )
		 VALUES (1, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET
		   arena_name = excluded.arena_name,
		   arena_address = excluded.arena_address,
		   arena_phone = excluded.arena_phone,
		   arena_email = excluded.arena_email,
		   currency_code = excluded.currency_code,
		   currency_symbol = excluded.currency_symbol,
		   walkin_pool_price_cents = excluded.walkin_pool_price_cents,
		   walkin_kids_price_cents = excluded.walkin_kids_price_cents,
		   walkin_both_price_cents = excluded.walkin_both_price_cents,
		   party_both_price_cents = excluded.party_both_price_cents,
		   party_packages_json = excluded.party_packages_json,
		   customer_email_enabled = excluded.customer_email_enabled,
		   audit_email_enabled = excluded.audit_email_enabled,
		   audit_email_to = excluded.audit_email_to,
		   audit_email_frequency = excluded.audit_email_frequency,
		   smtp_host = excluded.smtp_host,
		   smtp_port = excluded.smtp_port,
		   smtp_username = excluded.smtp_username,
		   smtp_password = excluded.smtp_password,
		   smtp_from = excluded.smtp_from,
		   updated_at = excluded.updated_at`,
		st.ArenaName, st.ArenaAddress, st.ArenaPhone, st.ArenaEmail, st.CurrencyCode, st.CurrencySymbol,
		st.WalkInPoolPriceCents, st.WalkInKidsPriceCents, st.WalkInBothPriceCents,
		st.PartyBothPriceCents, string(partyPkgsBytes),
		boolToInt(st.CustomerEmailEnabled), boolToInt(st.AuditEmailEnabled), st.AuditEmailTo, st.AuditEmailFrequency,
		st.SMTPHost, st.SMTPPort, st.SMTPUsername, st.SMTPPassword, st.SMTPFrom,
		st.LastAuditExportAt, st.LastAuditEmailSentAt, st.LastAuditEmailStatus, st.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	_, _ = s.db.ExecContext(ctx, `UPDATE membership_plans SET currency = ?`, st.CurrencyCode)
	_, _ = s.db.ExecContext(ctx, `UPDATE zones SET walkin_price_cents = ? WHERE id = 'swimming_pool'`, st.WalkInPoolPriceCents)
	_, _ = s.db.ExecContext(ctx, `UPDATE zones SET walkin_price_cents = ? WHERE id = 'kids_play'`, st.WalkInKidsPriceCents)
	return s.GetSettings(ctx)
}

func (s *SQLiteStore) RecordAudit(ctx context.Context, entry models.AuditLog) error {
	if entry.ID == "" {
		entry.ID = auth.NewID("aud")
	}
	if entry.CreatedAt == "" {
		entry.CreatedAt = nowISO()
	}
	if entry.ActorUsername == "" {
		entry.ActorUsername = "system"
	}
	if entry.DetailsJSON == "" {
		entry.DetailsJSON = "{}"
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO audit_logs (id, actor_id, actor_username, actor_role, action, entity_type, entity_id, summary, details_json, ip_address, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		entry.ID, entry.ActorID, entry.ActorUsername, entry.ActorRole, entry.Action,
		entry.EntityType, entry.EntityID, entry.Summary, entry.DetailsJSON, entry.IPAddress, entry.CreatedAt,
	)
	return err
}

func (s *SQLiteStore) QueryAuditLogs(ctx context.Context, q models.AuditQuery) ([]models.AuditLog, error) {
	if q.Limit <= 0 || q.Limit > 500 {
		q.Limit = 100
	}
	var clauses []string
	var args []interface{}

	if kw := strings.TrimSpace(q.Query); kw != "" {
		like := "%" + kw + "%"
		clauses = append(clauses, "(LOWER(summary) LIKE LOWER(?) OR LOWER(actor_username) LIKE LOWER(?) OR LOWER(entity_id) LIKE LOWER(?) OR LOWER(entity_type) LIKE LOWER(?) OR LOWER(action) LIKE LOWER(?) OR LOWER(details_json) LIKE LOWER(?))")
		args = append(args, like, like, like, like, like, like)
	}
	if et := strings.TrimSpace(q.EntityType); et != "" {
		parts := strings.Split(et, ",")
		var placeholders []string
		for _, p := range parts {
			p = strings.TrimSpace(p)
			if p != "" {
				placeholders = append(placeholders, "?")
				args = append(args, p)
			}
		}
		if len(placeholders) > 0 {
			clauses = append(clauses, "entity_type IN ("+strings.Join(placeholders, ",")+")")
		}
	}
	if act := strings.TrimSpace(q.Action); act != "" {
		clauses = append(clauses, "action = ?")
		args = append(args, act)
	}
	if actor := strings.TrimSpace(q.Actor); actor != "" {
		clauses = append(clauses, "LOWER(actor_username) LIKE LOWER(?)")
		args = append(args, "%"+actor+"%")
	}
	if from := strings.TrimSpace(q.FromDate); from != "" {
		clauses = append(clauses, "created_at >= ?")
		args = append(args, from)
	}
	if to := strings.TrimSpace(q.ToDate); to != "" {
		if len(to) == 10 {
			to += "T23:59:59Z"
		}
		clauses = append(clauses, "created_at <= ?")
		args = append(args, to)
	}

	var fromTable string
	switch strings.ToLower(strings.TrimSpace(q.Scope)) {
	case "archived":
		fromTable = "audit_logs_archive"
	case "all":
		fromTable = `(SELECT id, actor_id, actor_username, actor_role, action, entity_type, entity_id, summary, details_json, ip_address, created_at FROM audit_logs
		              UNION ALL
		              SELECT id, actor_id, actor_username, actor_role, action, entity_type, entity_id, summary, details_json, ip_address, created_at FROM audit_logs_archive)`
	default:
		fromTable = "audit_logs"
	}
	sqlQuery := `SELECT id, actor_id, actor_username, actor_role, action, entity_type, entity_id, summary, details_json, ip_address, created_at FROM ` + fromTable
	if len(clauses) > 0 {
		sqlQuery += " WHERE " + strings.Join(clauses, " AND ")
	}
	sqlQuery += " ORDER BY created_at DESC LIMIT ?"
	args = append(args, q.Limit)

	rows, err := s.db.QueryContext(ctx, sqlQuery, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []models.AuditLog{}
	for rows.Next() {
		var a models.AuditLog
		if err := rows.Scan(&a.ID, &a.ActorID, &a.ActorUsername, &a.ActorRole, &a.Action,
			&a.EntityType, &a.EntityID, &a.Summary, &a.DetailsJSON, &a.IPAddress, &a.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *SQLiteStore) ArchiveOldAuditLogs(ctx context.Context, cutoffISO string) (int, error) {
	if strings.TrimSpace(cutoffISO) == "" {
		cutoffISO = time.Now().UTC().AddDate(0, -1, 0).Format(time.RFC3339)
	}
	now := nowISO()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.ExecContext(ctx,
		`INSERT OR IGNORE INTO audit_logs_archive (id, actor_id, actor_username, actor_role, action, entity_type, entity_id, summary, details_json, ip_address, created_at, archived_at, exported_at)
		 SELECT id, actor_id, actor_username, actor_role, action, entity_type, entity_id, summary, details_json, ip_address, created_at, ?, ''
		 FROM audit_logs WHERE created_at < ?`,
		now, cutoffISO,
	)
	if err != nil {
		return 0, err
	}
	moved, _ := res.RowsAffected()
	if _, err := tx.ExecContext(ctx, `DELETE FROM audit_logs WHERE created_at < ?`, cutoffISO); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return int(moved), nil
}

func (s *SQLiteStore) GetAuditStats(ctx context.Context) (*models.AuditStats, error) {
	stats := &models.AuditStats{
		RetentionCutoffISO: time.Now().UTC().AddDate(0, -1, 0).Format(time.RFC3339),
	}
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_logs`).Scan(&stats.ActiveCount)
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_logs_archive`).Scan(&stats.ArchivedCount)
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_logs_archive WHERE exported_at != ''`).Scan(&stats.ExportedArchivedCount)
	if st, err := s.GetSettings(ctx); err == nil {
		stats.LastExportAt = st.LastAuditExportAt
		stats.LastEmailSentAt = st.LastAuditEmailSentAt
		stats.LastEmailStatus = st.LastAuditEmailStatus
	}
	return stats, nil
}

func (s *SQLiteStore) MarkArchivedAuditExported(ctx context.Context) (int, error) {
	now := nowISO()
	res, err := s.db.ExecContext(ctx, `UPDATE audit_logs_archive SET exported_at = ? WHERE exported_at = ''`, now)
	if err != nil {
		return 0, err
	}
	_, _ = s.db.ExecContext(ctx, `UPDATE arena_settings SET last_audit_export_at = ? WHERE id = 1`, now)
	var totalExported int
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_logs_archive WHERE exported_at != ''`).Scan(&totalExported)
	n, _ := res.RowsAffected()
	if totalExported > int(n) {
		return totalExported, nil
	}
	return int(n), nil
}

func (s *SQLiteStore) CleanupExportedAuditLogs(ctx context.Context) (int, error) {
	var totalArchived, exportedCount int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_logs_archive`).Scan(&totalArchived); err != nil {
		return 0, err
	}
	if totalArchived == 0 {
		return 0, errors.New("no archived old audit logs to clean up")
	}
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_logs_archive WHERE exported_at != ''`).Scan(&exportedCount); err != nil {
		return 0, err
	}
	if exportedCount == 0 {
		return 0, errors.New("export old audit logs to zipped Excel before cleaning up")
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM audit_logs_archive WHERE exported_at != ''`)
	if err != nil {
		return 0, err
	}
	deleted, _ := res.RowsAffected()
	return int(deleted), nil
}

func (s *SQLiteStore) RecordAuditEmailStatus(ctx context.Context, sentAt, status string) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE arena_settings SET last_audit_email_sent_at = ?, last_audit_email_status = ? WHERE id = 1`,
		sentAt, status,
	)
	return err
}

// --- Walk-In Non-Registered Entries & Billing ---

func (s *SQLiteStore) CreateWalkIn(ctx context.Context, w models.WalkInEntry) (*models.WalkInEntry, error) {
	todayStr := time.Now().In(time.Local).Format("2006-01-02")
	if blocking, err := s.IsWalkInBlockedOnDate(ctx, todayStr); err != nil {
		return nil, err
	} else if blocking != nil {
		return nil, fmt.Errorf("walk-ins are not allowed today (%s): club booked for birthday party %s (%s, %s-%s)",
			todayStr, blocking.BookingNumber, blocking.HostName, blocking.StartTime, blocking.EndTime)
	}
	w.GuardianName = strings.TrimSpace(w.GuardianName)
	w.GuardianPhone = strings.TrimSpace(w.GuardianPhone)
	if w.GuardianName == "" || w.GuardianPhone == "" {
		return nil, errors.New("guardian name and phone are required")
	}

	var cleanKids []string
	for _, k := range w.KidsNames {
		if trimmed := strings.TrimSpace(k); trimmed != "" {
			cleanKids = append(cleanKids, trimmed)
		}
	}
	if len(cleanKids) == 0 {
		return nil, errors.New("at least 1 kid name is required")
	}
	w.KidsNames = cleanKids
	if w.KidsCount < len(cleanKids) {
		w.KidsCount = len(cleanKids)
	}
	if w.AdultsCount < 0 {
		w.AdultsCount = 0
	}
	if strings.TrimSpace(w.ZoneAccess) == "" {
		return nil, errors.New("zone_access is required")
	}

	// Verify target zone(s) exist and are open
	zones, err := s.ListZones(ctx)
	if err != nil {
		return nil, err
	}
	var matchedZone *models.Zone
	for i := range zones {
		z := &zones[i]
		if w.ZoneAccess == z.ID {
			matchedZone = z
		}
		if (w.ZoneAccess == "both" || w.ZoneAccess == "all" || w.ZoneAccess == z.ID) && z.Status != "open" {
			return nil, fmt.Errorf("%s is currently %s", z.Name, z.Status)
		}
	}
	if w.ZoneAccess != "both" && w.ZoneAccess != "all" && matchedZone == nil {
		return nil, fmt.Errorf("unknown facility %q", w.ZoneAccess)
	}

	settings, err := s.GetSettings(ctx)
	if err != nil {
		return nil, err
	}
	if w.UnitPriceCents <= 0 {
		if w.ZoneAccess == "both" || w.ZoneAccess == "all" {
			w.UnitPriceCents = settings.WalkInBothPriceCents
		} else if matchedZone != nil && matchedZone.WalkInPriceCents > 0 {
			w.UnitPriceCents = matchedZone.WalkInPriceCents
		} else if w.ZoneAccess == "swimming_pool" {
			w.UnitPriceCents = settings.WalkInPoolPriceCents
		} else {
			w.UnitPriceCents = settings.WalkInKidsPriceCents
		}
	}
	if w.DiscountPercent < 0 {
		w.DiscountPercent = 0
	} else if w.DiscountPercent > 100 {
		w.DiscountPercent = 100
	}
	billableGuests := w.KidsCount + w.AdultsCount
	if billableGuests < 1 {
		billableGuests = 1
	}
	subtotal := w.UnitPriceCents * billableGuests
	if w.DiscountPercent > 0 {
		w.DiscountCents = int(math.Round(float64(subtotal) * w.DiscountPercent / 100.0))
	} else if w.DiscountCents < 0 {
		w.DiscountCents = 0
	}
	entryNet := subtotal - w.DiscountCents
	if entryNet < 0 {
		entryNet = 0
	}
	foodItems, foodTotalCents, err := s.resolveFoodItems(ctx, w.FoodItems)
	if err != nil {
		return nil, err
	}
	w.EntryTotalCents = entryNet
	w.FoodItems = foodItems
	w.FoodTotalCents = foodTotalCents
	w.TotalCents = entryNet + foodTotalCents
	w.Currency = settings.CurrencyCode
	if w.Currency == "" {
		w.Currency = "INR"
	}
	if w.PaymentMethod == "" {
		w.PaymentMethod = "upi"
	}
	cashTend, cashChg, err := resolveCashTenderedAndChange(w.PaymentMethod, w.TotalCents, w.CashTenderedCents)
	if err != nil {
		return nil, err
	}
	w.CashTenderedCents = cashTend
	w.CashChangeCents = cashChg
	if w.ID == "" {
		w.ID = auth.NewID("walk")
	}
	if w.BillNumber == "" {
		short := strings.ToUpper(strings.TrimPrefix(w.ID, "walk_"))
		if len(short) > 6 {
			short = short[:6]
		}
		w.BillNumber = fmt.Sprintf("BILL-%s-%s", time.Now().Format("20060102"), short)
	}
	now := nowISO()
	w.Status = "inside"
	w.CheckedInAt = now

	kidsJSON, err := json.Marshal(w.KidsNames)
	if err != nil {
		return nil, err
	}
	foodJSON, err := json.Marshal(w.FoodItems)
	if err != nil {
		return nil, err
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	w.GuardianEmail = strings.TrimSpace(w.GuardianEmail)
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO walkin_entries (id, bill_number, guardian_name, guardian_phone, guardian_email, guardian_aadhaar, kids_names_json, kids_count, adults_count, zone_access, unit_price_cents, discount_percent, discount_cents, food_items_json, food_total_cents, total_cents, cash_tendered_cents, cash_change_cents, currency, payment_method, waiver_signed, status, notes, created_by, checked_in_at, checked_out_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'inside', ?, ?, ?, '')`,
		w.ID, w.BillNumber, w.GuardianName, w.GuardianPhone, w.GuardianEmail, strings.TrimSpace(w.GuardianAadhaar),
		string(kidsJSON), w.KidsCount, w.AdultsCount, w.ZoneAccess, w.UnitPriceCents, w.DiscountPercent, w.DiscountCents,
		string(foodJSON), w.FoodTotalCents, w.TotalCents, w.CashTenderedCents, w.CashChangeCents, w.Currency, w.PaymentMethod, boolToInt(w.WaiverSigned), w.Notes, w.CreatedBy, now,
	); err != nil {
		return nil, err
	}

	noteText := fmt.Sprintf("Walk-in (%d kids: %s)", w.KidsCount, strings.Join(w.KidsNames, ", "))
	if w.AdultsCount > 0 {
		noteText += fmt.Sprintf(" + %d adults", w.AdultsCount)
	}
	if w.DiscountPercent > 0 {
		noteText += fmt.Sprintf(" (%.0f%% discount)", w.DiscountPercent)
	}
	if len(w.FoodItems) > 0 {
		noteText += " + Food: " + formatFoodOrderSummary(w.FoodItems)
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO financial_transactions (id, bill_number, source, reference_id, customer_name, customer_phone, customer_email, zone_access, kids_count, amount_cents, cash_tendered_cents, cash_change_cents, currency, payment_method, notes, created_by, created_at)
		 VALUES (?, ?, 'walkin', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		auth.NewID("fin"), w.BillNumber, w.ID, w.GuardianName, w.GuardianPhone, w.GuardianEmail,
		w.ZoneAccess, w.KidsCount, w.TotalCents, w.CashTenderedCents, w.CashChangeCents, w.Currency, w.PaymentMethod, noteText, w.CreatedBy, now,
	); err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &w, nil
}

func formatFoodOrderSummary(items []models.WalkInFoodItem) string {
	parts := make([]string, 0, len(items))
	for _, it := range items {
		parts = append(parts, fmt.Sprintf("%dx %s", it.Qty, it.Name))
	}
	return strings.Join(parts, ", ")
}

type walkInRowScanner interface {
	Scan(dest ...interface{}) error
}

func scanWalkInEntry(scanner walkInRowScanner) (models.WalkInEntry, error) {
	var w models.WalkInEntry
	var kidsJSON, foodJSON string
	var waiverInt int
	err := scanner.Scan(&w.ID, &w.BillNumber, &w.GuardianName, &w.GuardianPhone, &w.GuardianEmail, &w.GuardianAadhaar, &kidsJSON,
		&w.KidsCount, &w.AdultsCount, &w.ZoneAccess, &w.UnitPriceCents, &w.DiscountPercent, &w.DiscountCents,
		&foodJSON, &w.FoodTotalCents, &w.TotalCents,
		&w.CashTenderedCents, &w.CashChangeCents, &w.Currency, &w.PaymentMethod, &waiverInt, &w.Status, &w.Notes, &w.CreatedBy, &w.CheckedInAt, &w.CheckedOutAt)
	if err != nil {
		return w, err
	}
	w.WaiverSigned = waiverInt == 1
	_ = json.Unmarshal([]byte(kidsJSON), &w.KidsNames)
	_ = json.Unmarshal([]byte(foodJSON), &w.FoodItems)
	if w.FoodItems == nil {
		w.FoodItems = []models.WalkInFoodItem{}
	}
	w.EntryTotalCents = w.TotalCents - w.FoodTotalCents
	if w.EntryTotalCents < 0 {
		w.EntryTotalCents = 0
	}
	return w, nil
}

func (s *SQLiteStore) ListWalkIns(ctx context.Context, status string, limit int) ([]models.WalkInEntry, error) {
	if limit <= 0 {
		limit = 50
	}
	q := `SELECT id, bill_number, guardian_name, guardian_phone, guardian_email, guardian_aadhaar, kids_names_json, kids_count, adults_count,
	             zone_access, unit_price_cents, discount_percent, discount_cents, food_items_json, food_total_cents, total_cents, cash_tendered_cents, cash_change_cents, currency, payment_method, waiver_signed, status, notes, created_by, checked_in_at, checked_out_at
	      FROM walkin_entries`
	var args []interface{}
	if strings.TrimSpace(status) != "" {
		q += ` WHERE status = ?`
		args = append(args, status)
	}
	q += ` ORDER BY checked_in_at DESC LIMIT ?`
	args = append(args, limit)

	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []models.WalkInEntry{}
	for rows.Next() {
		w, err := scanWalkInEntry(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

func (s *SQLiteStore) CheckOutWalkIn(ctx context.Context, id string) (*models.WalkInEntry, error) {
	now := nowISO()
	res, err := s.db.ExecContext(ctx, `UPDATE walkin_entries SET status='checked_out', checked_out_at=? WHERE id=?`, now, id)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, sql.ErrNoRows
	}
	row := s.db.QueryRowContext(ctx,
		`SELECT id, bill_number, guardian_name, guardian_phone, guardian_email, guardian_aadhaar, kids_names_json, kids_count, adults_count,
		        zone_access, unit_price_cents, discount_percent, discount_cents, food_items_json, food_total_cents, total_cents, cash_tendered_cents, cash_change_cents, currency, payment_method, waiver_signed, status, notes, created_by, checked_in_at, checked_out_at
		 FROM walkin_entries WHERE id = ?`, id,
	)
	w, err := scanWalkInEntry(row)
	if err != nil {
		return nil, err
	}
	return &w, nil
}

// --- Food & Snacks Menu + Counter Orders ---

func normalizeFoodCategory(cat string) string {
	switch strings.ToLower(strings.TrimSpace(cat)) {
	case "popcorn":
		return "popcorn"
	case "snacks", "snack":
		return "snacks"
	case "cool_drinks", "cooldrinks", "drinks", "beverages":
		return "cool_drinks"
	case "combo":
		return "combo"
	default:
		return "other"
	}
}

func (s *SQLiteStore) ListFoodItems(ctx context.Context, includeUnavailable bool) ([]models.FoodItem, error) {
	q := `SELECT id, name, category, description, price_cents, currency, available, created_at, updated_at FROM food_items`
	if !includeUnavailable {
		q += ` WHERE available = 1`
	}
	q += ` ORDER BY CASE category WHEN 'popcorn' THEN 1 WHEN 'snacks' THEN 2 WHEN 'cool_drinks' THEN 3 WHEN 'combo' THEN 4 ELSE 5 END, name ASC`
	rows, err := s.db.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.FoodItem{}
	for rows.Next() {
		var it models.FoodItem
		var availInt int
		if err := rows.Scan(&it.ID, &it.Name, &it.Category, &it.Description, &it.PriceCents, &it.Currency, &availInt, &it.CreatedAt, &it.UpdatedAt); err != nil {
			return nil, err
		}
		it.Available = availInt == 1
		out = append(out, it)
	}
	return out, rows.Err()
}

func (s *SQLiteStore) CreateFoodItem(ctx context.Context, it models.FoodItem) (*models.FoodItem, error) {
	it.Name = strings.TrimSpace(it.Name)
	if it.Name == "" {
		return nil, errors.New("food item name is required")
	}
	if it.PriceCents <= 0 {
		return nil, errors.New("price must be greater than zero")
	}
	settings, _ := s.GetSettings(ctx)
	it.Category = normalizeFoodCategory(it.Category)
	it.Description = strings.TrimSpace(it.Description)
	if strings.TrimSpace(it.Currency) == "" {
		if settings != nil && settings.CurrencyCode != "" {
			it.Currency = settings.CurrencyCode
		} else {
			it.Currency = "INR"
		}
	}
	if it.ID == "" {
		it.ID = auth.NewID("food")
	}
	now := nowISO()
	it.CreatedAt = now
	it.UpdatedAt = now
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO food_items (id, name, category, description, price_cents, currency, available, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		it.ID, it.Name, it.Category, it.Description, it.PriceCents, it.Currency, boolToInt(it.Available), it.CreatedAt, it.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	return &it, nil
}

func (s *SQLiteStore) UpdateFoodItem(ctx context.Context, it models.FoodItem) (*models.FoodItem, error) {
	it.Name = strings.TrimSpace(it.Name)
	if it.Name == "" {
		return nil, errors.New("food item name is required")
	}
	if it.PriceCents <= 0 {
		return nil, errors.New("price must be greater than zero")
	}
	it.Category = normalizeFoodCategory(it.Category)
	it.Description = strings.TrimSpace(it.Description)
	now := nowISO()
	res, err := s.db.ExecContext(ctx,
		`UPDATE food_items SET name=?, category=?, description=?, price_cents=?, available=?, updated_at=? WHERE id=?`,
		it.Name, it.Category, it.Description, it.PriceCents, boolToInt(it.Available), now, it.ID,
	)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, sql.ErrNoRows
	}
	var out models.FoodItem
	var availInt int
	err = s.db.QueryRowContext(ctx, `SELECT id, name, category, description, price_cents, currency, available, created_at, updated_at FROM food_items WHERE id=?`, it.ID).
		Scan(&out.ID, &out.Name, &out.Category, &out.Description, &out.PriceCents, &out.Currency, &availInt, &out.CreatedAt, &out.UpdatedAt)
	if err != nil {
		return nil, err
	}
	out.Available = availInt == 1
	return &out, nil
}

func (s *SQLiteStore) DeleteFoodItem(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM food_items WHERE id=?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func (s *SQLiteStore) resolveFoodItems(ctx context.Context, requested []models.WalkInFoodItem) ([]models.WalkInFoodItem, int, error) {
	if len(requested) == 0 {
		return []models.WalkInFoodItem{}, 0, nil
	}
	qtyByID := make(map[string]int)
	orderIDs := make([]string, 0, len(requested))
	for _, r := range requested {
		id := strings.TrimSpace(r.FoodItemID)
		if id == "" || r.Qty <= 0 {
			continue
		}
		if _, seen := qtyByID[id]; !seen {
			orderIDs = append(orderIDs, id)
		}
		qtyByID[id] += r.Qty
	}
	if len(orderIDs) == 0 {
		return []models.WalkInFoodItem{}, 0, nil
	}
	resolved := make([]models.WalkInFoodItem, 0, len(orderIDs))
	totalCents := 0
	for _, id := range orderIDs {
		var name, cat string
		var price, avail int
		err := s.db.QueryRowContext(ctx, `SELECT name, category, price_cents, available FROM food_items WHERE id=?`, id).
			Scan(&name, &cat, &price, &avail)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil, 0, fmt.Errorf("food item %q not found", id)
			}
			return nil, 0, err
		}
		if avail != 1 {
			return nil, 0, fmt.Errorf("%s is currently out of stock", name)
		}
		qty := qtyByID[id]
		lineTotal := price * qty
		totalCents += lineTotal
		resolved = append(resolved, models.WalkInFoodItem{
			FoodItemID:     id,
			Name:           name,
			Category:       cat,
			Qty:            qty,
			UnitPriceCents: price,
			LineTotalCents: lineTotal,
		})
	}
	return resolved, totalCents, nil
}

func (s *SQLiteStore) CreateFoodOrder(ctx context.Context, o models.FoodOrder) (*models.FoodOrder, error) {
	items, totalCents, err := s.resolveFoodItems(ctx, o.Items)
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, errors.New("select at least 1 food or drink item to place an order")
	}
	o.Items = items
	o.TotalCents = totalCents
	o.CustomerName = strings.TrimSpace(o.CustomerName)
	if o.CustomerName == "" {
		o.CustomerName = "Counter Guest"
	}
	o.CustomerPhone = strings.TrimSpace(o.CustomerPhone)
	o.Notes = strings.TrimSpace(o.Notes)
	settings, _ := s.GetSettings(ctx)
	if settings != nil && settings.CurrencyCode != "" {
		o.Currency = settings.CurrencyCode
	} else {
		o.Currency = "INR"
	}
	if strings.TrimSpace(o.PaymentMethod) == "" {
		o.PaymentMethod = "cash"
	}
	tend, chg, err := resolveCashTenderedAndChange(o.PaymentMethod, o.TotalCents, o.CashTenderedCents)
	if err != nil {
		return nil, err
	}
	o.CashTenderedCents = tend
	o.CashChangeCents = chg
	if o.ID == "" {
		o.ID = auth.NewID("forder")
	}
	if o.OrderNumber == "" {
		short := strings.ToUpper(strings.TrimPrefix(o.ID, "forder_"))
		if len(short) > 6 {
			short = short[:6]
		}
		o.OrderNumber = fmt.Sprintf("CAFE-%s-%s", time.Now().Format("20060102"), short)
	}
	o.CreatedAt = nowISO()
	itemsJSON, err := json.Marshal(o.Items)
	if err != nil {
		return nil, err
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO food_orders (id, order_number, walkin_id, customer_name, customer_phone, items_json, total_cents, cash_tendered_cents, cash_change_cents, currency, payment_method, notes, created_by, created_at)
		 VALUES (?, ?, '', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		o.ID, o.OrderNumber, o.CustomerName, o.CustomerPhone, string(itemsJSON), o.TotalCents,
		o.CashTenderedCents, o.CashChangeCents, o.Currency, o.PaymentMethod, o.Notes, o.CreatedBy, o.CreatedAt,
	); err != nil {
		return nil, err
	}

	noteText := "Food/Snacks Order: " + formatFoodOrderSummary(o.Items)
	if o.Notes != "" {
		noteText += " — " + o.Notes
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO financial_transactions (id, bill_number, source, reference_id, customer_name, customer_phone, customer_email, zone_access, kids_count, amount_cents, cash_tendered_cents, cash_change_cents, currency, payment_method, notes, created_by, created_at)
		 VALUES (?, ?, 'food_order', ?, ?, ?, '', 'cafe', 0, ?, ?, ?, ?, ?, ?, ?, ?)`,
		auth.NewID("fin"), o.OrderNumber, o.ID, o.CustomerName, o.CustomerPhone,
		o.TotalCents, o.CashTenderedCents, o.CashChangeCents, o.Currency, o.PaymentMethod, noteText, o.CreatedBy, o.CreatedAt,
	); err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &o, nil
}

func (s *SQLiteStore) ListFoodOrders(ctx context.Context, limit int) ([]models.FoodOrder, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, order_number, customer_name, customer_phone, items_json, total_cents, cash_tendered_cents, cash_change_cents, currency, payment_method, notes, created_by, created_at
		 FROM food_orders ORDER BY created_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.FoodOrder{}
	for rows.Next() {
		var o models.FoodOrder
		var itemsJSON string
		if err := rows.Scan(&o.ID, &o.OrderNumber, &o.CustomerName, &o.CustomerPhone, &itemsJSON, &o.TotalCents,
			&o.CashTenderedCents, &o.CashChangeCents, &o.Currency, &o.PaymentMethod, &o.Notes, &o.CreatedBy, &o.CreatedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(itemsJSON), &o.Items)
		if o.Items == nil {
			o.Items = []models.WalkInFoodItem{}
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// --- Birthday Party Club Bookings & Combination Pricing ---

func partyDateBounds() (today time.Time, minDateStr string, maxExclusive time.Time, maxAllowedDateStr string) {
	now := time.Now().In(time.Local)
	today = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local)
	maxExclusive = today.AddDate(0, 1, 0)
	return today, today.Format("2006-01-02"), maxExclusive, maxExclusive.AddDate(0, 0, -1).Format("2006-01-02")
}

func validatePartyWindow(dateStr, startTime, endTime string) error {
	dateStr = strings.TrimSpace(dateStr)
	if dateStr == "" {
		return errors.New("party date is required (YYYY-MM-DD)")
	}
	partyDate, err := time.ParseInLocation("2006-01-02", dateStr, time.Local)
	if err != nil {
		return errors.New("invalid party date format (expected YYYY-MM-DD)")
	}
	today, _, maxExclusive, _ := partyDateBounds()
	if partyDate.Before(today) {
		return errors.New("cannot book a birthday party for a past date")
	}
	if !partyDate.Before(maxExclusive) {
		return fmt.Errorf("birthday booking must be less than 1 month ahead (latest allowed: %s)", maxExclusive.AddDate(0, 0, -1).Format("2006-01-02"))
	}
	st, err := time.Parse("15:04", strings.TrimSpace(startTime))
	if err != nil {
		return errors.New("invalid start time (expected HH:MM)")
	}
	et, err := time.Parse("15:04", strings.TrimSpace(endTime))
	if err != nil {
		return errors.New("invalid end time (expected HH:MM)")
	}
	if !st.Before(et) {
		return errors.New("party end time must be after start time")
	}
	return nil
}

func resolveZoneIDsForBooking(zones []models.Zone, zoneAccess string) (normalizedAccess string, selectedIDs []string, err error) {
	raw := strings.TrimSpace(zoneAccess)
	if raw == "" {
		return "", nil, errors.New("select at least one open facility for the birthday booking")
	}
	zoneMap := make(map[string]models.Zone, len(zones))
	openZones := make([]models.Zone, 0, len(zones))
	for _, z := range zones {
		zoneMap[z.ID] = z
		if z.Status == "open" {
			openZones = append(openZones, z)
		}
	}
	if raw == "both" || raw == "all" {
		if len(openZones) == 0 {
			return "", nil, errors.New("no open facilities available for birthday booking")
		}
		for _, z := range openZones {
			selectedIDs = append(selectedIDs, z.ID)
		}
		sort.Strings(selectedIDs)
		return raw, selectedIDs, nil
	}
	seen := map[string]bool{}
	for _, part := range strings.Split(raw, ",") {
		id := strings.TrimSpace(part)
		if id == "" || seen[id] {
			continue
		}
		z, ok := zoneMap[id]
		if !ok {
			return "", nil, fmt.Errorf("unknown facility %q", id)
		}
		if z.Status != "open" {
			return "", nil, fmt.Errorf("%s is currently %s", z.Name, z.Status)
		}
		seen[id] = true
		selectedIDs = append(selectedIDs, id)
	}
	if len(selectedIDs) == 0 {
		return "", nil, errors.New("select at least one open facility for the birthday booking")
	}
	sort.Strings(selectedIDs)
	return strings.Join(selectedIDs, ","), selectedIDs, nil
}

func resolvePartyBasePrice(zones []models.Zone, settings *models.ArenaSettings, selectedIDs []string) (int, string) {
	zoneMap := make(map[string]models.Zone, len(zones))
	openCount := 0
	for _, z := range zones {
		zoneMap[z.ID] = z
		if z.Status == "open" {
			openCount++
		}
	}
	selKey := strings.Join(selectedIDs, ",")
	if settings != nil {
		for _, pkg := range settings.PartyPackages {
			if pkg.PriceCents <= 0 || len(pkg.ZoneIDs) == 0 {
				continue
			}
			sorted := append([]string(nil), pkg.ZoneIDs...)
			sort.Strings(sorted)
			if strings.Join(sorted, ",") == selKey {
				label := strings.TrimSpace(pkg.Name)
				if label == "" {
					label = "Custom Facility Combo Package"
				}
				return pkg.PriceCents, label
			}
		}
	}
	if len(selectedIDs) == 1 {
		z := zoneMap[selectedIDs[0]]
		price := z.PartyPriceCents
		if price <= 0 {
			price = 499900
		}
		return price, z.Name + " Birthday Rate"
	}
	if settings != nil && openCount >= 2 && len(selectedIDs) == openCount && settings.PartyBothPriceCents > 0 {
		return settings.PartyBothPriceCents, "All-Facilities Birthday Combo"
	}
	total := 0
	for _, id := range selectedIDs {
		p := zoneMap[id].PartyPriceCents
		if p <= 0 {
			p = 499900
		}
		total += p
	}
	return total, "Combined Facilities Birthday Rate"
}

func scanPartyBooking(scanner walkInRowScanner) (models.PartyBooking, error) {
	var b models.PartyBooking
	var foodJSON string
	err := scanner.Scan(&b.ID, &b.BookingNumber, &b.HostName, &b.HostPhone, &b.HostEmail, &b.BirthdayKidName, &b.BirthdayKidAge,
		&b.PartyDate, &b.StartTime, &b.EndTime, &b.ZoneAccess, &b.GuestsCount, &b.BasePriceCents, &b.DiscountPercent, &b.DiscountCents,
		&foodJSON, &b.FoodTotalCents, &b.TotalCents, &b.CashTenderedCents, &b.CashChangeCents, &b.Currency, &b.PaymentMethod,
		&b.Status, &b.Notes, &b.CreatedBy, &b.CreatedAt, &b.UpdatedAt)
	if err != nil {
		return b, err
	}
	_ = json.Unmarshal([]byte(foodJSON), &b.FoodItems)
	if b.FoodItems == nil {
		b.FoodItems = []models.WalkInFoodItem{}
	}
	return b, nil
}

func (s *SQLiteStore) ListPartyBookings(ctx context.Context, dateStr, status string, limit int) ([]models.PartyBooking, error) {
	if limit <= 0 {
		limit = 100
	}
	q := `SELECT id, booking_number, host_name, host_phone, host_email, birthday_kid_name, birthday_kid_age,
	             party_date, start_time, end_time, zone_access, guests_count, base_price_cents, discount_percent, discount_cents,
	             food_items_json, food_total_cents, total_cents, cash_tendered_cents, cash_change_cents, currency, payment_method,
	             status, notes, created_by, created_at, updated_at
	      FROM party_bookings WHERE 1=1`
	var args []interface{}
	if strings.TrimSpace(dateStr) != "" {
		q += ` AND party_date = ?`
		args = append(args, strings.TrimSpace(dateStr))
	}
	if strings.TrimSpace(status) != "" {
		q += ` AND status = ?`
		args = append(args, strings.TrimSpace(status))
	}
	q += ` ORDER BY party_date ASC, start_time ASC LIMIT ?`
	args = append(args, limit)

	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.PartyBooking{}
	for rows.Next() {
		b, err := scanPartyBooking(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func (s *SQLiteStore) IsWalkInBlockedOnDate(ctx context.Context, dateStr string) (*models.PartyBooking, error) {
	list, err := s.ListPartyBookings(ctx, dateStr, "confirmed", 1)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, nil
	}
	return &list[0], nil
}

func (s *SQLiteStore) CheckPartyAvailability(ctx context.Context, dateStr, startTime, endTime, zoneAccess string) (*models.PartyAvailabilityResponse, error) {
	_, minDateStr, _, maxDateStr := partyDateBounds()
	if strings.TrimSpace(startTime) == "" {
		startTime = "14:00"
	}
	if strings.TrimSpace(endTime) == "" {
		endTime = "17:00"
	}
	if strings.TrimSpace(zoneAccess) == "" {
		zoneAccess = "both"
	}
	resp := &models.PartyAvailabilityResponse{
		Date:             strings.TrimSpace(dateStr),
		StartTime:        strings.TrimSpace(startTime),
		EndTime:          strings.TrimSpace(endTime),
		ZoneAccess:       strings.TrimSpace(zoneAccess),
		MinDate:          minDateStr,
		MaxDate:          maxDateStr,
		ExistingBookings: []models.PartyBooking{},
	}

	if blocker, err := s.IsWalkInBlockedOnDate(ctx, minDateStr); err == nil && blocker != nil {
		resp.WalkInBlockedToday = true
	}

	if strings.TrimSpace(dateStr) == "" {
		resp.Available = false
		resp.Reason = "Select a party date within the next month"
		return resp, nil
	}
	existing, err := s.ListPartyBookings(ctx, dateStr, "confirmed", 20)
	if err != nil {
		return nil, err
	}
	resp.ExistingBookings = existing

	if err := validatePartyWindow(dateStr, startTime, endTime); err != nil {
		resp.Available = false
		resp.Reason = err.Error()
		return resp, nil
	}

	zones, err := s.ListZones(ctx)
	if err != nil {
		return nil, err
	}
	settings, err := s.GetSettings(ctx)
	if err != nil {
		return nil, err
	}
	normAccess, selectedIDs, err := resolveZoneIDsForBooking(zones, zoneAccess)
	if err != nil {
		resp.Available = false
		resp.Reason = err.Error()
		return resp, nil
	}
	resp.ZoneAccess = normAccess
	resp.BasePriceCents, resp.PriceSource = resolvePartyBasePrice(zones, settings, selectedIDs)

	reqSet := make(map[string]bool, len(selectedIDs))
	for _, id := range selectedIDs {
		reqSet[id] = true
	}
	for _, ex := range existing {
		if ex.StartTime < resp.EndTime && resp.StartTime < ex.EndTime {
			_, exIDs, err := resolveZoneIDsForBooking(zones, ex.ZoneAccess)
			if err != nil {
				resp.Available = false
				resp.Reason = fmt.Sprintf("Time slot overlaps with booking %s (%s–%s)", ex.BookingNumber, ex.StartTime, ex.EndTime)
				return resp, nil
			}
			for _, eid := range exIDs {
				if reqSet[eid] {
					resp.Available = false
					resp.Reason = fmt.Sprintf("Selected facility already booked by %s (%s, %s–%s)", ex.HostName, ex.BookingNumber, ex.StartTime, ex.EndTime)
					return resp, nil
				}
			}
		}
	}

	resp.Available = true
	return resp, nil
}

func (s *SQLiteStore) CreatePartyBooking(ctx context.Context, b models.PartyBooking) (*models.PartyBooking, error) {
	b.HostName = strings.TrimSpace(b.HostName)
	b.HostPhone = strings.TrimSpace(b.HostPhone)
	b.HostEmail = strings.TrimSpace(b.HostEmail)
	b.BirthdayKidName = strings.TrimSpace(b.BirthdayKidName)
	b.PartyDate = strings.TrimSpace(b.PartyDate)
	b.StartTime = strings.TrimSpace(b.StartTime)
	b.EndTime = strings.TrimSpace(b.EndTime)
	b.Notes = strings.TrimSpace(b.Notes)
	if b.HostName == "" || b.HostPhone == "" {
		return nil, errors.New("host name and phone are required")
	}
	if b.GuestsCount <= 0 {
		b.GuestsCount = 15
	}

	avail, err := s.CheckPartyAvailability(ctx, b.PartyDate, b.StartTime, b.EndTime, b.ZoneAccess)
	if err != nil {
		return nil, err
	}
	if !avail.Available {
		return nil, errors.New(avail.Reason)
	}
	b.ZoneAccess = avail.ZoneAccess

	settings, err := s.GetSettings(ctx)
	if err != nil {
		return nil, err
	}
	if b.BasePriceCents <= 0 {
		b.BasePriceCents = avail.BasePriceCents
	}
	if b.DiscountPercent < 0 {
		b.DiscountPercent = 0
	} else if b.DiscountPercent > 100 {
		b.DiscountPercent = 100
	}
	if b.DiscountPercent > 0 {
		b.DiscountCents = int(math.Round(float64(b.BasePriceCents) * b.DiscountPercent / 100.0))
	} else if b.DiscountCents < 0 {
		b.DiscountCents = 0
	}
	partyNet := b.BasePriceCents - b.DiscountCents
	if partyNet < 0 {
		partyNet = 0
	}

	foodItems, foodTotal, err := s.resolveFoodItems(ctx, b.FoodItems)
	if err != nil {
		return nil, err
	}
	b.FoodItems = foodItems
	b.FoodTotalCents = foodTotal
	b.TotalCents = partyNet + foodTotal
	if strings.TrimSpace(settings.CurrencyCode) != "" {
		b.Currency = settings.CurrencyCode
	} else {
		b.Currency = "INR"
	}
	if strings.TrimSpace(b.PaymentMethod) == "" {
		b.PaymentMethod = "upi"
	}
	tend, chg, err := resolveCashTenderedAndChange(b.PaymentMethod, b.TotalCents, b.CashTenderedCents)
	if err != nil {
		return nil, err
	}
	b.CashTenderedCents = tend
	b.CashChangeCents = chg
	b.Status = "confirmed"
	if b.ID == "" {
		b.ID = auth.NewID("pty")
	}
	if b.BookingNumber == "" {
		short := strings.ToUpper(strings.TrimPrefix(b.ID, "pty_"))
		if len(short) > 6 {
			short = short[:6]
		}
		b.BookingNumber = fmt.Sprintf("PTY-%s-%s", strings.ReplaceAll(b.PartyDate, "-", ""), short)
	}
	now := nowISO()
	b.CreatedAt = now
	b.UpdatedAt = now
	foodJSON, err := json.Marshal(b.FoodItems)
	if err != nil {
		return nil, err
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO party_bookings (id, booking_number, host_name, host_phone, host_email, birthday_kid_name, birthday_kid_age, party_date, start_time, end_time, zone_access, guests_count, base_price_cents, discount_percent, discount_cents, food_items_json, food_total_cents, total_cents, cash_tendered_cents, cash_change_cents, currency, payment_method, status, notes, created_by, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'confirmed', ?, ?, ?, ?)`,
		b.ID, b.BookingNumber, b.HostName, b.HostPhone, b.HostEmail, b.BirthdayKidName, b.BirthdayKidAge,
		b.PartyDate, b.StartTime, b.EndTime, b.ZoneAccess, b.GuestsCount, b.BasePriceCents, b.DiscountPercent, b.DiscountCents,
		string(foodJSON), b.FoodTotalCents, b.TotalCents, b.CashTenderedCents, b.CashChangeCents, b.Currency, b.PaymentMethod,
		b.Notes, b.CreatedBy, b.CreatedAt, b.UpdatedAt,
	); err != nil {
		return nil, err
	}

	noteText := fmt.Sprintf("Birthday Party (%s %s-%s, %d guests)", b.PartyDate, b.StartTime, b.EndTime, b.GuestsCount)
	if len(b.FoodItems) > 0 {
		noteText += " + Food: " + formatFoodOrderSummary(b.FoodItems)
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO financial_transactions (id, bill_number, source, reference_id, customer_name, customer_phone, customer_email, zone_access, kids_count, amount_cents, cash_tendered_cents, cash_change_cents, currency, payment_method, notes, created_by, created_at)
		 VALUES (?, ?, 'party_booking', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		auth.NewID("fin"), b.BookingNumber, b.ID, b.HostName, b.HostPhone, b.HostEmail,
		b.ZoneAccess, b.GuestsCount, b.TotalCents, b.CashTenderedCents, b.CashChangeCents, b.Currency, b.PaymentMethod, noteText, b.CreatedBy, b.CreatedAt,
	); err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &b, nil
}

func (s *SQLiteStore) UpdatePartyBookingStatus(ctx context.Context, id, status string) (*models.PartyBooking, error) {
	status = strings.ToLower(strings.TrimSpace(status))
	switch status {
	case "confirmed", "completed", "cancelled":
	default:
		return nil, errors.New("status must be confirmed, completed, or cancelled")
	}
	now := nowISO()
	res, err := s.db.ExecContext(ctx, `UPDATE party_bookings SET status=?, updated_at=? WHERE id=?`, status, now, id)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, sql.ErrNoRows
	}
	row := s.db.QueryRowContext(ctx,
		`SELECT id, booking_number, host_name, host_phone, host_email, birthday_kid_name, birthday_kid_age,
		        party_date, start_time, end_time, zone_access, guests_count, base_price_cents, discount_percent, discount_cents,
		        food_items_json, food_total_cents, total_cents, cash_tendered_cents, cash_change_cents, currency, payment_method,
		        status, notes, created_by, created_at, updated_at
		 FROM party_bookings WHERE id=?`, id)
	b, err := scanPartyBooking(row)
	if err != nil {
		return nil, err
	}
	return &b, nil
}

// --- Employee Salaries & Facility Expenses ---

func (s *SQLiteStore) CreateExpense(ctx context.Context, e models.Expense) (*models.Expense, error) {
	e.Title = strings.TrimSpace(e.Title)
	e.Category = strings.TrimSpace(strings.ToLower(e.Category))
	if e.Category == "" {
		e.Category = "other"
	}
	if e.AmountCents <= 0 {
		return nil, errors.New("amount must be greater than zero")
	}
	if e.ID == "" {
		e.ID = auth.NewID("exp")
	}
	if e.VoucherNumber == "" {
		short := strings.ToUpper(strings.TrimPrefix(e.ID, "exp_"))
		if len(short) > 6 {
			short = short[:6]
		}
		e.VoucherNumber = fmt.Sprintf("VCH-%s-%s", time.Now().Format("20060102"), short)
	}
	if e.ExpenseDate == "" {
		e.ExpenseDate = time.Now().Format("2006-01-02")
	}
	if e.PaymentMethod == "" {
		e.PaymentMethod = "bank_transfer"
	}
	settings, _ := s.GetSettings(ctx)
	if e.Currency == "" {
		if settings != nil && settings.CurrencyCode != "" {
			e.Currency = settings.CurrencyCode
		} else {
			e.Currency = "INR"
		}
	}
	var empParam interface{}
	if strings.TrimSpace(e.EmployeeID) != "" {
		empParam = e.EmployeeID
		if emp, err := s.GetEmployeeByID(ctx, e.EmployeeID); err == nil {
			e.EmployeeName = emp.FullName
			if e.Title == "" {
				e.Title = "Salary Payout — " + emp.FullName
			}
		}
	}
	if e.Title == "" {
		return nil, errors.New("expense title is required")
	}
	now := nowISO()
	e.CreatedAt = now
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO expenses (id, voucher_number, category, title, employee_id, employee_name, amount_cents, currency, payment_method, expense_date, notes, created_by, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		e.ID, e.VoucherNumber, e.Category, e.Title, empParam, e.EmployeeName,
		e.AmountCents, e.Currency, e.PaymentMethod, e.ExpenseDate, e.Notes, e.CreatedBy, now,
	)
	if err != nil {
		return nil, err
	}
	return &e, nil
}

func (s *SQLiteStore) ListExpenses(ctx context.Context, category string, limit int) ([]models.Expense, error) {
	if limit <= 0 {
		limit = 200
	}
	q := `SELECT id, voucher_number, category, title, COALESCE(employee_id,''), employee_name, amount_cents, currency, payment_method, expense_date, notes, created_by, created_at FROM expenses`
	var args []interface{}
	if strings.TrimSpace(category) != "" {
		q += ` WHERE category = ?`
		args = append(args, category)
	}
	q += ` ORDER BY expense_date DESC, created_at DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.Expense{}
	for rows.Next() {
		var e models.Expense
		if err := rows.Scan(&e.ID, &e.VoucherNumber, &e.Category, &e.Title, &e.EmployeeID, &e.EmployeeName,
			&e.AmountCents, &e.Currency, &e.PaymentMethod, &e.ExpenseDate, &e.Notes, &e.CreatedBy, &e.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *SQLiteStore) DeleteExpense(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM expenses WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// --- Financial Audit Reports (Daily / Weekly / Monthly / Yearly) ---

func periodKeysFromTime(t time.Time) (dayKey, weekKey, monthKey, yearKey string) {
	d := t.Format("2006-01-02")
	y, w := t.ISOWeek()
	return d, fmt.Sprintf("%04d-W%02d", y, w), t.Format("2006-01"), t.Format("2006")
}

func (s *SQLiteStore) GetFinanceReport(ctx context.Context, period string) (*models.FinanceReport, error) {
	switch period {
	case "daily", "weekly", "monthly", "yearly":
	default:
		period = "daily"
	}
	settings, err := s.GetSettings(ctx)
	if err != nil {
		return nil, err
	}

	rows, err := s.db.QueryContext(ctx,
		`SELECT id, bill_number, source, reference_id, customer_name, customer_phone, customer_email, zone_access, kids_count, amount_cents, cash_tendered_cents, cash_change_cents, currency, payment_method, notes, created_by, created_at
		 FROM financial_transactions ORDER BY created_at DESC LIMIT 1000`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	now := time.Now()
	todayKey, weekKeyNow, monthKeyNow, yearKeyNow := periodKeysFromTime(now)

	report := &models.FinanceReport{
		Period:            period,
		CurrencyCode:      settings.CurrencyCode,
		CurrencySymbol:    settings.CurrencySymbol,
		ByZone:            map[string]int{},
		ByPaymentMethod:   map[string]int{},
		ByExpenseCategory: map[string]int{},
		Buckets:           []models.FinancePeriodBucket{},
		Transactions:      []models.FinancialTransaction{},
		Expenses:          []models.Expense{},
	}

	bucketMap := map[string]*models.FinancePeriodBucket{}
	getBucket := func(label string) *models.FinancePeriodBucket {
		if b, ok := bucketMap[label]; ok {
			return b
		}
		b := &models.FinancePeriodBucket{Label: label}
		bucketMap[label] = b
		return b
	}
	pickBucketKey := func(d, w, m, y string) string {
		switch period {
		case "weekly":
			return w
		case "monthly":
			return m
		case "yearly":
			return y
		default:
			return d
		}
	}

	for rows.Next() {
		var ft models.FinancialTransaction
		if err := rows.Scan(&ft.ID, &ft.BillNumber, &ft.Source, &ft.ReferenceID, &ft.CustomerName, &ft.CustomerPhone, &ft.CustomerEmail,
			&ft.ZoneAccess, &ft.KidsCount, &ft.AmountCents, &ft.CashTenderedCents, &ft.CashChangeCents, &ft.Currency, &ft.PaymentMethod, &ft.Notes, &ft.CreatedBy, &ft.CreatedAt); err != nil {
			return nil, err
		}
		report.Transactions = append(report.Transactions, ft)

		tParsed, err := time.Parse(time.RFC3339, ft.CreatedAt)
		if err != nil {
			tParsed = now
		}
		dKey, wKey, mKey, yKey := periodKeysFromTime(tParsed.In(time.Local))

		if dKey == todayKey {
			report.TodayCents += ft.AmountCents
			report.TodayCount++
		}
		if wKey == weekKeyNow {
			report.WeekCents += ft.AmountCents
			report.WeekCount++
		}
		if mKey == monthKeyNow {
			report.MonthCents += ft.AmountCents
			report.MonthCount++
		}
		if yKey == yearKeyNow {
			report.YearCents += ft.AmountCents
			report.YearCount++
		}

		inSelectedScope := (period == "daily" && dKey == todayKey) ||
			(period == "weekly" && wKey == weekKeyNow) ||
			(period == "monthly" && mKey == monthKeyNow) ||
			(period == "yearly" && yKey == yearKeyNow)
		if inSelectedScope {
			report.ByZone[ft.ZoneAccess] += ft.AmountCents
			report.ByPaymentMethod[ft.PaymentMethod] += ft.AmountCents
		}

		b := getBucket(pickBucketKey(dKey, wKey, mKey, yKey))
		b.Transactions++
		b.TotalCents += ft.AmountCents
		if ft.Source == "walkin" {
			b.WalkInBills++
			b.WalkInKidsCount += ft.KidsCount
			b.WalkInCents += ft.AmountCents
		} else if ft.Source == "food_order" {
			b.FoodBills++
			b.FoodCents += ft.AmountCents
		} else if ft.Source == "party_booking" {
			b.PartyBills++
			b.PartyCents += ft.AmountCents
		} else {
			b.MembershipBills++
			b.MembershipCents += ft.AmountCents
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Aggregate employee salaries & operational expenses
	expList, err := s.ListExpenses(ctx, "", 1000)
	if err != nil {
		return nil, err
	}
	report.Expenses = expList
	for _, ex := range expList {
		tExp, err := time.ParseInLocation("2006-01-02", ex.ExpenseDate, time.Local)
		if err != nil {
			if t2, err2 := time.Parse(time.RFC3339, ex.CreatedAt); err2 == nil {
				tExp = t2.In(time.Local)
			} else {
				tExp = now
			}
		}
		dKey, wKey, mKey, yKey := periodKeysFromTime(tExp)

		if dKey == todayKey {
			report.TodayExpensesCents += ex.AmountCents
		}
		if wKey == weekKeyNow {
			report.WeekExpensesCents += ex.AmountCents
		}
		if mKey == monthKeyNow {
			report.MonthExpensesCents += ex.AmountCents
		}
		if yKey == yearKeyNow {
			report.YearExpensesCents += ex.AmountCents
		}

		inSelectedScope := (period == "daily" && dKey == todayKey) ||
			(period == "weekly" && wKey == weekKeyNow) ||
			(period == "monthly" && mKey == monthKeyNow) ||
			(period == "yearly" && yKey == yearKeyNow)
		if inSelectedScope {
			report.ByExpenseCategory[ex.Category] += ex.AmountCents
		}

		b := getBucket(pickBucketKey(dKey, wKey, mKey, yKey))
		b.ExpensesCents += ex.AmountCents
		if ex.Category == "salary" {
			b.SalariesCents += ex.AmountCents
		} else {
			b.OtherExpensesCents += ex.AmountCents
		}
	}

	report.TodayNetCents = report.TodayCents - report.TodayExpensesCents
	report.WeekNetCents = report.WeekCents - report.WeekExpensesCents
	report.MonthNetCents = report.MonthCents - report.MonthExpensesCents
	report.YearNetCents = report.YearCents - report.YearExpensesCents

	keys := make([]string, 0, len(bucketMap))
	for k := range bucketMap {
		keys = append(keys, k)
	}
	sort.Sort(sort.Reverse(sort.StringSlice(keys)))
	for _, k := range keys {
		b := bucketMap[k]
		b.NetCents = b.TotalCents - b.ExpensesCents
		report.Buckets = append(report.Buckets, *b)
	}
	return report, nil
}
