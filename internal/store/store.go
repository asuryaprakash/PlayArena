package store

import (
	"context"

	"playarena/internal/models"
)

// Store defines the persistence contract shared across local SQLite and cloud PostgreSQL.
type Store interface {
	Close() error
	Migrate(ctx context.Context) error
	SeedDefaults(ctx context.Context) error

	// Employees / Auth
	GetEmployeeByUsername(ctx context.Context, username string) (*models.Employee, error)
	GetEmployeeByID(ctx context.Context, id string) (*models.Employee, error)
	ListEmployees(ctx context.Context) ([]models.Employee, error)
	CreateEmployee(ctx context.Context, emp models.Employee) (*models.Employee, error)
	UpdateEmployee(ctx context.Context, emp models.Employee) (*models.Employee, error)
	UpdateEmployeeActive(ctx context.Context, id string, active bool) error

	// Zones / Facilities
	ListZones(ctx context.Context) ([]models.Zone, error)
	CreateZone(ctx context.Context, z models.Zone) (*models.Zone, error)
	UpdateZone(ctx context.Context, z models.Zone) (*models.Zone, error)
	DeleteZone(ctx context.Context, id string) error

	// Customers & Dependents
	ListCustomers(ctx context.Context, query string) ([]models.Customer, error)
	GetCustomer(ctx context.Context, id string) (*models.Customer, error)
	GetCustomerByPhone(ctx context.Context, phone string) (*models.Customer, error)
	CreateCustomer(ctx context.Context, c models.Customer) (*models.Customer, error)
	UpdateCustomer(ctx context.Context, c models.Customer) (*models.Customer, error)
	DeleteCustomer(ctx context.Context, id string) error
	ListDependents(ctx context.Context, guardianID string) ([]models.Customer, error)

	// Plans & Memberships
	ListPlans(ctx context.Context, includeInactive bool) ([]models.MembershipPlan, error)
	CreatePlan(ctx context.Context, p models.MembershipPlan) (*models.MembershipPlan, error)
	UpdatePlan(ctx context.Context, p models.MembershipPlan) (*models.MembershipPlan, error)
	UpdatePlanActive(ctx context.Context, id string, active bool) (*models.MembershipPlan, error)
	DeletePlan(ctx context.Context, id string) error
	ListMemberships(ctx context.Context, customerID, status string) ([]models.Membership, error)
	GetMembershipByID(ctx context.Context, id string) (*models.Membership, error)
	GetMembershipByQR(ctx context.Context, qrToken string) (*models.Membership, error)
	CreateMembership(ctx context.Context, m models.Membership) (*models.Membership, error)
	RenewMembership(ctx context.Context, id, newEndDate string, addVisits, amountCents, cashTenderedCents int, paymentMethod string) (*models.Membership, error)
	UpdateMembershipStatus(ctx context.Context, id, status string) (*models.Membership, error)
	DeleteMembership(ctx context.Context, id string) error

	// QR Access & Occupancy
	ProcessQRScan(ctx context.Context, req models.ScanRequest, staffUsername string) (*models.ScanResponse, error)
	ForceCheckOut(ctx context.Context, customerID, zoneID, staffUsername string) error
	ListActiveOccupants(ctx context.Context, zoneID string) ([]models.ActiveOccupant, error)
	ListAccessLogs(ctx context.Context, zoneID string, limit int) ([]models.AccessLog, error)

	// Employee Maintenance Services
	ListMaintenanceTasks(ctx context.Context, zoneID, status string) ([]models.MaintenanceTask, error)
	CreateMaintenanceTask(ctx context.Context, t models.MaintenanceTask) (*models.MaintenanceTask, error)
	UpdateMaintenanceTaskStatus(ctx context.Context, id, status string) (*models.MaintenanceTask, error)
	ListMaintenanceLogs(ctx context.Context, zoneID string, limit int) ([]models.MaintenanceLog, error)
	CreateMaintenanceLog(ctx context.Context, l models.MaintenanceLog) (*models.MaintenanceLog, error)

	// Walk-In Guest Entries, Food Menu/Orders, Expenses & Financial Audit
	CreateWalkIn(ctx context.Context, w models.WalkInEntry) (*models.WalkInEntry, error)
	ListWalkIns(ctx context.Context, status string, limit int) ([]models.WalkInEntry, error)
	CheckOutWalkIn(ctx context.Context, id string) (*models.WalkInEntry, error)
	ListFoodItems(ctx context.Context, includeUnavailable bool) ([]models.FoodItem, error)
	CreateFoodItem(ctx context.Context, it models.FoodItem) (*models.FoodItem, error)
	UpdateFoodItem(ctx context.Context, it models.FoodItem) (*models.FoodItem, error)
	DeleteFoodItem(ctx context.Context, id string) error
	CreateFoodOrder(ctx context.Context, o models.FoodOrder) (*models.FoodOrder, error)
	ListFoodOrders(ctx context.Context, limit int) ([]models.FoodOrder, error)
	CheckPartyAvailability(ctx context.Context, dateStr, startTime, endTime, zoneAccess string) (*models.PartyAvailabilityResponse, error)
	CreatePartyBooking(ctx context.Context, b models.PartyBooking) (*models.PartyBooking, error)
	ListPartyBookings(ctx context.Context, dateStr, status string, limit int) ([]models.PartyBooking, error)
	UpdatePartyBookingStatus(ctx context.Context, id, status string) (*models.PartyBooking, error)
	IsWalkInBlockedOnDate(ctx context.Context, dateStr string) (*models.PartyBooking, error)
	CreateExpense(ctx context.Context, e models.Expense) (*models.Expense, error)
	ListExpenses(ctx context.Context, category string, limit int) ([]models.Expense, error)
	DeleteExpense(ctx context.Context, id string) error
	GetFinanceReport(ctx context.Context, period string) (*models.FinanceReport, error)

	// Audit History & 1-Month Archive Lifecycle
	RecordAudit(ctx context.Context, entry models.AuditLog) error
	QueryAuditLogs(ctx context.Context, q models.AuditQuery) ([]models.AuditLog, error)
	ArchiveOldAuditLogs(ctx context.Context, cutoffISO string) (int, error)
	GetAuditStats(ctx context.Context) (*models.AuditStats, error)
	MarkArchivedAuditExported(ctx context.Context) (int, error)
	CleanupExportedAuditLogs(ctx context.Context) (int, error)
	RecordAuditEmailStatus(ctx context.Context, sentAt, status string) error

	// Dashboard, Settings & Mobile Portal
	GetSettings(ctx context.Context) (*models.ArenaSettings, error)
	UpdateSettings(ctx context.Context, s models.ArenaSettings) (*models.ArenaSettings, error)
	GetDashboardSummary(ctx context.Context) (*models.DashboardSummary, error)
	GetMobilePassByQR(ctx context.Context, qrToken string) (*models.MobilePassResponse, error)
	GetMobilePassByPhone(ctx context.Context, phone string) (*models.MobilePassResponse, error)
}
