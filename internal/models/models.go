package models

import "strings"

// Employee represents a staff member operating desktop, scanner, or maintenance tools.
type Employee struct {
	ID              string `json:"id"`
	Username        string `json:"username"`
	FullName        string `json:"full_name"`
	Email           string `json:"email"`
	Phone           string `json:"phone"`
	Role            string `json:"role"` // admin, front_desk, lifeguard, play_attendant, maintenance
	PhotoData          string `json:"photo_data"`
	AadhaarNumber      string `json:"aadhaar_number"`
	AadhaarCopyData    string `json:"aadhaar_copy_data"`
	MonthlySalaryCents int    `json:"monthly_salary_cents"`
	PasswordHash       string `json:"-"`
	Active             bool   `json:"active"`
	CreatedAt          string `json:"created_at"`
	UpdatedAt          string `json:"updated_at"`
}

// Zone represents a facility / controlled area inside the center.
type Zone struct {
	ID               string `json:"id"`
	Name             string `json:"name"`
	Description      string `json:"description"`
	MaxCapacity      int    `json:"max_capacity"`
	CurrentOccupancy int    `json:"current_occupancy"`
	WalkInPriceCents int    `json:"walkin_price_cents"`
	PartyPriceCents  int    `json:"party_price_cents"`
	MinAge           int    `json:"min_age"`
	MaxAge           int    `json:"max_age"`
	Status           string `json:"status"` // open, maintenance, closed
	UpdatedAt        string `json:"updated_at"`
}

// Customer represents an adult member, parent/guardian, or child/minor dependent.
type Customer struct {
	ID                    string `json:"id"`
	FullName              string `json:"full_name"`
	Phone                 string `json:"phone"`
	Email                 string `json:"email"`
	DateOfBirth           string `json:"date_of_birth"`
	EmergencyContactName  string `json:"emergency_contact_name"`
	EmergencyContactPhone string `json:"emergency_contact_phone"`
	MedicalNotes          string `json:"medical_notes"`
	WaiverSigned          bool   `json:"waiver_signed"`
	WaiverSignedAt        string `json:"waiver_signed_at"`
	GuardianID            string `json:"guardian_id"`
	GuardianName          string `json:"guardian_name,omitempty"`
	IsMinor               bool   `json:"is_minor"`
	PhotoData             string `json:"photo_data"`
	AadhaarNumber         string `json:"aadhaar_number"`
	AadhaarCopyData       string `json:"aadhaar_copy_data"`
	CreatedAt             string `json:"created_at"`
	UpdatedAt             string `json:"updated_at"`
	EmailStatus           string `json:"email_status,omitempty"`
}

// MembershipPlan defines pricing, duration, visit count, and allowed zones.
type MembershipPlan struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Description  string `json:"description"`
	ZoneAccess   string `json:"zone_access"` // swimming_pool, kids_play, both
	PlanType     string `json:"plan_type"`   // unlimited, visit_pack, day_pass
	DurationDays int    `json:"duration_days"`
	TotalVisits  int    `json:"total_visits"` // 0 for unlimited
	PriceCents   int    `json:"price_cents"`
	Currency     string `json:"currency"`
	Active       bool   `json:"active"`
	CreatedAt    string `json:"created_at"`
}

// Membership links a customer to a plan and carries their unique QR pass token.
type Membership struct {
	ID              string `json:"id"`
	CustomerID        string  `json:"customer_id"`
	CustomerName      string  `json:"customer_name,omitempty"`
	CustomerPhone     string  `json:"customer_phone,omitempty"`
	CustomerEmail     string  `json:"customer_email,omitempty"`
	CustomerIsMinor   bool    `json:"customer_is_minor,omitempty"`
	WaiverSigned    bool   `json:"waiver_signed,omitempty"`
	MedicalNotes    string `json:"medical_notes,omitempty"`
	PlanID          string `json:"plan_id"`
	PlanName        string `json:"plan_name,omitempty"`
	ZoneAccess      string `json:"zone_access,omitempty"`
	PlanType        string `json:"plan_type,omitempty"`
	QRToken         string `json:"qr_token"`
	Status          string `json:"status"` // active, expired, frozen, cancelled
	StartDate       string `json:"start_date"`
	EndDate         string `json:"end_date"`
	RemainingVisits int     `json:"remaining_visits"` // -1 = unlimited
	DiscountPercent   float64 `json:"discount_percent"`
	AmountPaidCents   int     `json:"amount_paid_cents"`
	CashTenderedCents int     `json:"cash_tendered_cents"`
	CashChangeCents   int     `json:"cash_change_cents"`
	PaymentMethod     string  `json:"payment_method"`
	CreatedBy       string `json:"created_by"`
	CreatedAt       string `json:"created_at"`
	UpdatedAt       string `json:"updated_at"`
	EmailStatus     string `json:"email_status,omitempty"`
}

// AccessLog records every QR scan attempt at a zone entrance or exit.
type AccessLog struct {
	ID           string `json:"id"`
	MembershipID string `json:"membership_id"`
	CustomerID   string `json:"customer_id"`
	CustomerName string `json:"customer_name,omitempty"`
	PlanName     string `json:"plan_name,omitempty"`
	QRToken      string `json:"qr_token"`
	ZoneID       string `json:"zone_id"`
	ZoneName     string `json:"zone_name,omitempty"`
	Action       string `json:"action"` // check_in, check_out, denied
	Status       string `json:"status"` // granted, denied
	Reason       string `json:"reason"`
	ScannerMode  string `json:"scanner_mode"` // usb_scanner, webcam, mobile
	ScannedBy    string `json:"scanned_by"`
	CreatedAt    string `json:"created_at"`
}

// ActiveOccupant shows who is currently checked into a zone.
type ActiveOccupant struct {
	CustomerID   string `json:"customer_id"`
	CustomerName string `json:"customer_name"`
	Phone        string `json:"phone"`
	IsMinor      bool   `json:"is_minor"`
	MedicalNotes string `json:"medical_notes"`
	ZoneID       string `json:"zone_id"`
	ZoneName     string `json:"zone_name"`
	MembershipID string `json:"membership_id"`
	QRToken      string `json:"qr_token"`
	CheckedInAt  string `json:"checked_in_at"`
	CheckedInBy  string `json:"checked_in_by"`
}

// ScanRequest is sent by USB scanners, webcam UI, or mobile staff apps.
type ScanRequest struct {
	QRToken     string `json:"qr_token"`
	ZoneID      string `json:"zone_id"`
	Action      string `json:"action"`       // auto, check_in, check_out
	ScannerMode string `json:"scanner_mode"` // usb_scanner, webcam, mobile
}

// ScanResponse returns full verification details and updated occupancy.
type ScanResponse struct {
	Allowed          bool        `json:"allowed"`
	ActionTaken      string      `json:"action_taken"` // check_in, check_out, denied
	Message          string      `json:"message"`
	ZoneID           string      `json:"zone_id"`
	ZoneName         string      `json:"zone_name"`
	CurrentOccupancy int         `json:"current_occupancy"`
	MaxCapacity      int         `json:"max_capacity"`
	Membership       *Membership `json:"membership,omitempty"`
	Customer         *Customer   `json:"customer,omitempty"`
	AccessLog        *AccessLog  `json:"access_log,omitempty"`
}

// MaintenanceTask tracks scheduled or ad-hoc facility maintenance duties.
type MaintenanceTask struct {
	ID           string `json:"id"`
	ZoneID       string `json:"zone_id"`
	ZoneName     string `json:"zone_name,omitempty"`
	Title        string `json:"title"`
	Category     string `json:"category"` // water_quality, sanitization, equipment_safety, cleaning, repair, inspection
	Description  string `json:"description"`
	Priority     string `json:"priority"` // low, medium, high, critical
	Status       string `json:"status"`   // pending, in_progress, completed, overdue
	AssignedTo   string `json:"assigned_to"`
	AssignedName string `json:"assigned_name,omitempty"`
	DueAt        string `json:"due_at"`
	CompletedAt  string `json:"completed_at"`
	CreatedBy    string `json:"created_by"`
	CreatedAt    string `json:"created_at"`
	UpdatedAt    string `json:"updated_at"`
}

// MaintenanceLog captures completed inspections, pool water chemistry, and sanitization records.
type MaintenanceLog struct {
	ID           string   `json:"id"`
	TaskID       string   `json:"task_id"`
	ZoneID       string   `json:"zone_id"`
	ZoneName     string   `json:"zone_name,omitempty"`
	EmployeeID   string   `json:"employee_id"`
	EmployeeName string   `json:"employee_name"`
	LogType      string   `json:"log_type"` // pool_water_check, sanitization, safety_inspection, repair, general
	ChlorinePPM  *float64 `json:"chlorine_ppm,omitempty"`
	PHLevel      *float64 `json:"ph_level,omitempty"`
	WaterTempC   *float64 `json:"water_temp_c,omitempty"`
	SafetyStatus string   `json:"safety_status"` // ok, attention, critical
	Notes        string   `json:"notes"`
	CreatedAt    string   `json:"created_at"`
}

// DashboardSummary aggregates key operational metrics for the desktop & mobile dashboards.
type DashboardSummary struct {
	Zones               []Zone            `json:"zones"`
	TotalCustomers      int               `json:"total_customers"`
	ActiveMemberships   int               `json:"active_memberships"`
	TodayCheckIns       int               `json:"today_check_ins"`
	PendingMaintTasks   int               `json:"pending_maint_tasks"`
	LatestPoolLog       *MaintenanceLog   `json:"latest_pool_log,omitempty"`
	RecentAccessLogs    []AccessLog       `json:"recent_access_logs"`
	ActiveOccupants     []ActiveOccupant  `json:"active_occupants"`
}

// MobilePassResponse returns everything needed for the member mobile app / PWA pass view.
type MobilePassResponse struct {
	Customer        Customer         `json:"customer"`
	Memberships     []Membership     `json:"memberships"`
	Dependents      []Customer       `json:"dependents"`
	Zones           []Zone           `json:"zones"`
	LatestPoolLog   *MaintenanceLog  `json:"latest_pool_log,omitempty"`
	RecentCheckIns  []AccessLog      `json:"recent_check_ins"`
}

// PartyPackageRule stores an admin-configurable birthday party price for a specific facility combination.
type PartyPackageRule struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	ZoneIDs    []string `json:"zone_ids"`
	PriceCents int      `json:"price_cents"`
}

// ArenaSettings holds configurable global settings such as center details, currency, walk-in rates, party pricing, and audit email schedule.
type ArenaSettings struct {
	ArenaName            string             `json:"arena_name"`
	ArenaAddress         string             `json:"arena_address"`
	ArenaPhone           string             `json:"arena_phone"`
	ArenaEmail           string             `json:"arena_email"`
	CurrencyCode         string             `json:"currency_code"`   // e.g. INR, USD, EUR, GBP, AED
	CurrencySymbol       string             `json:"currency_symbol"` // e.g. ₹, $, €, £
	WalkInPoolPriceCents int                `json:"walkin_pool_price_cents"`
	WalkInKidsPriceCents int                `json:"walkin_kids_price_cents"`
	WalkInBothPriceCents int                `json:"walkin_both_price_cents"`
	PartyBothPriceCents  int                `json:"party_both_price_cents"`
	PartyPackages        []PartyPackageRule `json:"party_packages"`
	CustomerEmailEnabled bool               `json:"customer_email_enabled"`
	AuditEmailEnabled    bool   `json:"audit_email_enabled"`
	AuditEmailTo         string `json:"audit_email_to"`
	AuditEmailFrequency  string `json:"audit_email_frequency"` // daily, weekly, monthly
	SMTPHost             string `json:"smtp_host"`
	SMTPPort             int    `json:"smtp_port"`
	SMTPUsername         string `json:"smtp_username"`
	SMTPPassword         string `json:"smtp_password,omitempty"`
	SMTPPasswordSet      bool   `json:"smtp_password_set"`
	SMTPFrom             string `json:"smtp_from"`
	LastAuditExportAt    string `json:"last_audit_export_at"`
	LastAuditEmailSentAt string `json:"last_audit_email_sent_at"`
	LastAuditEmailStatus string `json:"last_audit_email_status"`
	UpdatedAt            string `json:"updated_at"`
}

// ApplySMTPProviderDefaults fills well-known SMTP host/port/from defaults when a provider username
// such as a @gmail.com account is supplied without an explicit host, and normalizes copied Gmail App Passwords.
func (st *ArenaSettings) ApplySMTPProviderDefaults() {
	if st == nil {
		return
	}
	user := strings.ToLower(strings.TrimSpace(st.SMTPUsername))
	if user == "" {
		return
	}
	if strings.TrimSpace(st.SMTPHost) == "" {
		switch {
		case strings.HasSuffix(user, "@gmail.com"), strings.HasSuffix(user, "@googlemail.com"):
			st.SMTPHost = "smtp.gmail.com"
			st.SMTPPort = 587
		case strings.HasSuffix(user, "@outlook.com"), strings.HasSuffix(user, "@hotmail.com"), strings.HasSuffix(user, "@live.com"):
			st.SMTPHost = "smtp-mail.outlook.com"
			st.SMTPPort = 587
		case strings.HasSuffix(user, "@zoho.com"), strings.HasSuffix(user, "@zoho.in"):
			st.SMTPHost = "smtp.zoho.com"
			st.SMTPPort = 587
		}
	}
	if strings.TrimSpace(st.SMTPFrom) == "" && strings.Contains(st.SMTPUsername, "@") {
		st.SMTPFrom = strings.TrimSpace(st.SMTPUsername)
	}
	if strings.Contains(strings.ToLower(st.SMTPHost), "gmail.") && len(st.SMTPPassword) == 19 && strings.Count(st.SMTPPassword, " ") == 3 {
		st.SMTPPassword = strings.ReplaceAll(st.SMTPPassword, " ", "")
	}
}

// AuditStats reports active (<=1 month) vs archived (>1 month) audit counts and export/email status.
type AuditStats struct {
	ActiveCount           int    `json:"active_count"`
	ArchivedCount         int    `json:"archived_count"`
	ExportedArchivedCount int    `json:"exported_archived_count"`
	RetentionCutoffISO    string `json:"retention_cutoff_iso"`
	LastExportAt          string `json:"last_export_at"`
	LastEmailSentAt       string `json:"last_email_sent_at"`
	LastEmailStatus       string `json:"last_email_status"`
}

// AuditLog records an immutable trail of all user, staff, access, and system changes.
type AuditLog struct {
	ID            string `json:"id"`
	ActorID       string `json:"actor_id"`
	ActorUsername string `json:"actor_username"`
	ActorRole     string `json:"actor_role"`
	Action        string `json:"action"`      // login, create, update, renew, status_change, qr_scan_granted, qr_scan_denied, checkout
	EntityType    string `json:"entity_type"` // auth, customer, membership, plan, employee, zone, access, maintenance_task, maintenance_log, settings
	EntityID      string `json:"entity_id"`
	Summary       string `json:"summary"`
	DetailsJSON   string `json:"details_json"`
	IPAddress     string `json:"ip_address"`
	CreatedAt     string `json:"created_at"`
}

// AuditQuery specifies fast multi-field search and filter criteria for audit history.
type AuditQuery struct {
	Query      string `json:"q"`
	EntityType string `json:"entity_type"`
	Action     string `json:"action"`
	Actor      string `json:"actor"`
	FromDate   string `json:"from"`
	ToDate     string `json:"to"`
	Scope      string `json:"scope"` // active (default), archived, all
	Limit      int    `json:"limit"`
}

// FoodItem represents an item in the Popcorn, Snacks & Cool Drinks menu.
type FoodItem struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Category    string `json:"category"` // popcorn, snacks, cool_drinks, combo, other
	Description string `json:"description"`
	PriceCents  int    `json:"price_cents"`
	Currency    string `json:"currency"`
	Available   bool   `json:"available"`
	CreatedAt   string `json:"created_at"`
	UpdatedAt   string `json:"updated_at"`
}

// WalkInFoodItem represents an ordered quantity of a food/drink item attached to a walk-in or food bill.
type WalkInFoodItem struct {
	FoodItemID     string `json:"food_item_id"`
	Name           string `json:"name"`
	Category       string `json:"category"`
	Qty            int    `json:"qty"`
	UnitPriceCents int    `json:"unit_price_cents"`
	LineTotalCents int    `json:"line_total_cents"`
}

// FoodOrder represents a standalone cafe/counter food & drinks bill.
type FoodOrder struct {
	ID                string           `json:"id"`
	OrderNumber       string           `json:"order_number"`
	CustomerName      string           `json:"customer_name"`
	CustomerPhone     string           `json:"customer_phone"`
	Items             []WalkInFoodItem `json:"items"`
	TotalCents        int              `json:"total_cents"`
	CashTenderedCents int              `json:"cash_tendered_cents"`
	CashChangeCents   int              `json:"cash_change_cents"`
	Currency          string           `json:"currency"`
	PaymentMethod     string           `json:"payment_method"`
	Notes             string           `json:"notes"`
	CreatedBy         string           `json:"created_by"`
	CreatedAt         string           `json:"created_at"`
}

// PartyBooking represents a birthday party reservation blocking walk-ins on the booked date.
type PartyBooking struct {
	ID                string           `json:"id"`
	BookingNumber     string           `json:"booking_number"`
	HostName          string           `json:"host_name"`
	HostPhone         string           `json:"host_phone"`
	HostEmail         string           `json:"host_email"`
	BirthdayKidName   string           `json:"birthday_kid_name"`
	BirthdayKidAge    int              `json:"birthday_kid_age"`
	PartyDate         string           `json:"party_date"` // YYYY-MM-DD
	StartTime         string           `json:"start_time"` // HH:MM
	EndTime           string           `json:"end_time"`   // HH:MM
	ZoneAccess        string           `json:"zone_access"`
	GuestsCount       int              `json:"guests_count"`
	BasePriceCents    int              `json:"base_price_cents"`
	DiscountPercent   float64          `json:"discount_percent"`
	DiscountCents     int              `json:"discount_cents"`
	FoodItems         []WalkInFoodItem `json:"food_items"`
	FoodTotalCents    int              `json:"food_total_cents"`
	TotalCents        int              `json:"total_cents"`
	CashTenderedCents int              `json:"cash_tendered_cents"`
	CashChangeCents   int              `json:"cash_change_cents"`
	Currency          string           `json:"currency"`
	PaymentMethod     string           `json:"payment_method"`
	Status            string           `json:"status"` // confirmed, completed, cancelled
	Notes             string           `json:"notes"`
	CreatedBy         string           `json:"created_by"`
	CreatedAt         string           `json:"created_at"`
	UpdatedAt         string           `json:"updated_at"`
	EmailStatus       string           `json:"email_status,omitempty"`
}

// PartyAvailabilityResponse reports real-time slot availability, date-window bounds (<1 month), resolved combination pricing, and walk-in block state.
type PartyAvailabilityResponse struct {
	Date               string         `json:"date"`
	StartTime          string         `json:"start_time"`
	EndTime            string         `json:"end_time"`
	ZoneAccess         string         `json:"zone_access"`
	Available          bool           `json:"available"`
	Reason             string         `json:"reason,omitempty"`
	MinDate            string         `json:"min_date"`
	MaxDate            string         `json:"max_date"`
	BasePriceCents     int            `json:"base_price_cents"`
	PriceSource        string         `json:"price_source"`
	WalkInBlockedToday bool           `json:"walkin_blocked_today"`
	ExistingBookings   []PartyBooking `json:"existing_bookings"`
}

// WalkInEntry represents a non-registered guest group (1 guardian + 1 or more kids) with generated bill.
type WalkInEntry struct {
	ID                string           `json:"id"`
	BillNumber        string           `json:"bill_number"`
	GuardianName      string           `json:"guardian_name"`
	GuardianPhone     string           `json:"guardian_phone"`
	GuardianEmail     string           `json:"guardian_email"`
	GuardianAadhaar   string           `json:"guardian_aadhaar"`
	KidsNames         []string         `json:"kids_names"`
	KidsCount         int              `json:"kids_count"`
	AdultsCount       int              `json:"adults_count"`
	ZoneAccess        string           `json:"zone_access"` // kids_play, swimming_pool, both
	UnitPriceCents    int              `json:"unit_price_cents"`
	DiscountPercent   float64          `json:"discount_percent"`
	DiscountCents     int              `json:"discount_cents"`
	EntryTotalCents   int              `json:"entry_total_cents"`
	FoodItems         []WalkInFoodItem `json:"food_items"`
	FoodTotalCents    int              `json:"food_total_cents"`
	TotalCents        int              `json:"total_cents"`
	CashTenderedCents int              `json:"cash_tendered_cents"`
	CashChangeCents   int              `json:"cash_change_cents"`
	Currency          string           `json:"currency"`
	PaymentMethod     string           `json:"payment_method"`
	WaiverSigned      bool             `json:"waiver_signed"`
	Status            string           `json:"status"` // inside, checked_out
	Notes             string           `json:"notes"`
	CreatedBy         string           `json:"created_by"`
	CheckedInAt       string           `json:"checked_in_at"`
	CheckedOutAt      string           `json:"checked_out_at"`
	EmailStatus       string           `json:"email_status,omitempty"`
}

// FinancialTransaction records every bill/payment for Daily, Weekly, Monthly, and Yearly financial audit.
type FinancialTransaction struct {
	ID                string `json:"id"`
	BillNumber        string `json:"bill_number"`
	Source            string `json:"source"` // walkin, membership, membership_renewal
	ReferenceID       string `json:"reference_id"`
	CustomerName      string `json:"customer_name"`
	CustomerPhone     string `json:"customer_phone"`
	CustomerEmail     string `json:"customer_email"`
	ZoneAccess        string `json:"zone_access"` // swimming_pool, kids_play, both
	KidsCount         int    `json:"kids_count"`
	AmountCents       int    `json:"amount_cents"`
	CashTenderedCents int    `json:"cash_tendered_cents"`
	CashChangeCents   int    `json:"cash_change_cents"`
	Currency          string `json:"currency"`
	PaymentMethod     string `json:"payment_method"`
	Notes             string `json:"notes"`
	CreatedBy         string `json:"created_by"`
	CreatedAt         string `json:"created_at"`
}

// Expense records employee salary payouts and facility/operational expenses for financial audits.
type Expense struct {
	ID            string `json:"id"`
	VoucherNumber string `json:"voucher_number"`
	Category      string `json:"category"` // salary, maintenance, utilities, supplies, rent, marketing, other
	Title         string `json:"title"`
	EmployeeID    string `json:"employee_id"`
	EmployeeName  string `json:"employee_name"`
	AmountCents   int    `json:"amount_cents"`
	Currency      string `json:"currency"`
	PaymentMethod string `json:"payment_method"`
	ExpenseDate   string `json:"expense_date"` // YYYY-MM-DD
	Notes         string `json:"notes"`
	CreatedBy     string `json:"created_by"`
	CreatedAt     string `json:"created_at"`
}

// FinancePeriodBucket aggregates revenue, expenses, and net profit for a day/week/month/year.
type FinancePeriodBucket struct {
	Label              string `json:"label"`
	Transactions       int    `json:"transactions"`
	WalkInBills        int    `json:"walkin_bills"`
	MembershipBills    int    `json:"membership_bills"`
	FoodBills          int    `json:"food_bills"`
	PartyBills         int    `json:"party_bills"`
	WalkInKidsCount    int    `json:"walkin_kids_count"`
	WalkInCents        int    `json:"walkin_cents"`
	MembershipCents    int    `json:"membership_cents"`
	FoodCents          int    `json:"food_cents"`
	PartyCents         int    `json:"party_cents"`
	TotalCents         int    `json:"total_cents"`
	SalariesCents      int    `json:"salaries_cents"`
	OtherExpensesCents int    `json:"other_expenses_cents"`
	ExpensesCents      int    `json:"expenses_cents"`
	NetCents           int    `json:"net_cents"`
}

// FinanceReport returns multi-period totals (daily, weekly, monthly, yearly), breakdowns, expenses, and ledger rows.
type FinanceReport struct {
	Period             string                 `json:"period"` // daily, weekly, monthly, yearly
	CurrencyCode       string                 `json:"currency_code"`
	CurrencySymbol     string                 `json:"currency_symbol"`
	TodayCents         int                    `json:"today_cents"`
	WeekCents          int                    `json:"week_cents"`
	MonthCents         int                    `json:"month_cents"`
	YearCents          int                    `json:"year_cents"`
	TodayCount         int                    `json:"today_count"`
	WeekCount          int                    `json:"week_count"`
	MonthCount         int                    `json:"month_count"`
	YearCount          int                    `json:"year_count"`
	TodayExpensesCents int                    `json:"today_expenses_cents"`
	WeekExpensesCents  int                    `json:"week_expenses_cents"`
	MonthExpensesCents int                    `json:"month_expenses_cents"`
	YearExpensesCents  int                    `json:"year_expenses_cents"`
	TodayNetCents      int                    `json:"today_net_cents"`
	WeekNetCents       int                    `json:"week_net_cents"`
	MonthNetCents      int                    `json:"month_net_cents"`
	YearNetCents       int                    `json:"year_net_cents"`
	ByZone             map[string]int         `json:"by_zone"`
	ByPaymentMethod    map[string]int         `json:"by_payment_method"`
	ByExpenseCategory  map[string]int         `json:"by_expense_category"`
	Buckets            []FinancePeriodBucket  `json:"buckets"`
	Transactions       []FinancialTransaction `json:"transactions"`
	Expenses           []Expense              `json:"expenses"`
}

