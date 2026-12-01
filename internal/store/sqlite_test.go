package store

import (
	"context"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"

	"playarena/internal/models"
	"playarena/migrations"
)

func newTestStore(t *testing.T) *SQLiteStore {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "test_playarena.db")
	st, err := NewSQLiteStore(dbPath, migrations.SQLiteInitSQL)
	if err != nil {
		t.Fatalf("NewSQLiteStore failed: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	ctx := context.Background()
	if err := st.Migrate(ctx); err != nil {
		t.Fatalf("Migrate failed: %v", err)
	}
	if err := st.SeedDefaults(ctx); err != nil {
		t.Fatalf("SeedDefaults failed: %v", err)
	}
	return st
}

func TestQRScanLifecycleAndRules(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()

	// 1. Seeded child Leo has a Kids Play 10-visit pack (PA-2002-KIDS-PACK)
	// Scanning Leo at Swimming Pool should be DENIED (wrong zone).
	res, err := st.ProcessQRScan(ctx, models.ScanRequest{
		QRToken: "PA-2002-KIDS-PACK",
		ZoneID:  "swimming_pool",
		Action:  "auto",
	}, "desk")
	if err != nil {
		t.Fatalf("ProcessQRScan failed: %v", err)
	}
	if res.Allowed {
		t.Fatalf("expected kids-only pass to be denied at swimming_pool")
	}

	// 2. Scanning Leo at Kids Play Area (also testing URL-wrapped QR format) should be GRANTED and deduct 1 visit (10 -> 9).
	res, err = st.ProcessQRScan(ctx, models.ScanRequest{
		QRToken: "https://playarena.local/mobile?qr=PA-2002-KIDS-PACK",
		ZoneID:  "kids_play",
		Action:  "auto",
	}, "desk")
	if err != nil {
		t.Fatalf("ProcessQRScan failed: %v", err)
	}
	if !res.Allowed || res.ActionTaken != "check_in" {
		t.Fatalf("expected check_in allowed, got allowed=%v action=%s msg=%s", res.Allowed, res.ActionTaken, res.Message)
	}
	if res.Membership.RemainingVisits != 9 {
		t.Fatalf("expected 9 remaining visits, got %d", res.Membership.RemainingVisits)
	}
	if res.CurrentOccupancy != 1 {
		t.Fatalf("expected occupancy 1, got %d", res.CurrentOccupancy)
	}

	// 3. Scanning Leo again at Kids Play Area with Action=auto should CHECK OUT cleanly without deducting another visit.
	res, err = st.ProcessQRScan(ctx, models.ScanRequest{
		QRToken: "PA-2002-KIDS-PACK",
		ZoneID:  "kids_play",
		Action:  "auto",
	}, "desk")
	if err != nil {
		t.Fatalf("ProcessQRScan checkout failed: %v", err)
	}
	if !res.Allowed || res.ActionTaken != "check_out" {
		t.Fatalf("expected check_out allowed, got allowed=%v action=%s", res.Allowed, res.ActionTaken)
	}
	if res.Membership.RemainingVisits != 9 {
		t.Fatalf("expected 9 remaining visits after checkout, got %d", res.Membership.RemainingVisits)
	}
	if res.CurrentOccupancy != 0 {
		t.Fatalf("expected occupancy 0 after checkout, got %d", res.CurrentOccupancy)
	}
}

func TestWaiverAndPoolMaintenanceSafety(t *testing.T) {
	st := newTestStore(t)
	ctx := context.Background()

	// Create customer WITHOUT waiver signed
	cust, err := st.CreateCustomer(ctx, models.Customer{
		FullName:     "No Waiver Guest",
		Phone:        "9000011111",
		WaiverSigned: false,
	})
	if err != nil {
		t.Fatalf("CreateCustomer failed: %v", err)
	}
	mem, err := st.CreateMembership(ctx, models.Membership{
		CustomerID: cust.ID,
		PlanID:     "plan_pool_day",
		CreatedBy:  "admin",
	})
	if err != nil {
		t.Fatalf("CreateMembership failed: %v", err)
	}

	res, err := st.ProcessQRScan(ctx, models.ScanRequest{
		QRToken: mem.QRToken,
		ZoneID:  "swimming_pool",
	}, "desk")
	if err != nil {
		t.Fatalf("ProcessQRScan failed: %v", err)
	}
	if res.Allowed {
		t.Fatalf("expected denial when waiver is not signed")
	}

	// Test pool water chemistry auto-evaluation
	clCritical := 0.2
	phOk := 7.4
	logEntry, err := st.CreateMaintenanceLog(ctx, models.MaintenanceLog{
		TaskID:       "task_pool_chem",
		ZoneID:       "swimming_pool",
		EmployeeID:   "emp_maint",
		EmployeeName: "Carlos Vega",
		LogType:      "pool_water_check",
		ChlorinePPM:  &clCritical,
		PHLevel:      &phOk,
		Notes:        "Low chlorine detected, dosing feeder.",
	})
	if err != nil {
		t.Fatalf("CreateMaintenanceLog failed: %v", err)
	}
	if logEntry.SafetyStatus != "critical" {
		t.Fatalf("expected critical safety status for 0.2 ppm chlorine, got %s", logEntry.SafetyStatus)
	}

	// Linked task should now be completed
	tasks, err := st.ListMaintenanceTasks(ctx, "swimming_pool", "completed")
	if err != nil {
		t.Fatalf("ListMaintenanceTasks failed: %v", err)
	}
	if len(tasks) == 0 {
		t.Fatalf("expected linked task_pool_chem to be marked completed")
	}
}
