package api

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"playarena/internal/exporter"
	"playarena/internal/models"
	"playarena/internal/store"
	"playarena/migrations"
	"playarena/web"
)

func setupTestServer(t *testing.T) *Server {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "api_test.db")
	st, err := store.NewSQLiteStore(dbPath, migrations.SQLiteInitSQL)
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
	return NewServer(st, "test-secret", "sqlite", web.Assets())
}

func TestEndToEndAPIWorkflow(t *testing.T) {
	srv := setupTestServer(t)

	// 1. Login as admin
	loginBody, _ := json.Marshal(map[string]string{"username": "admin", "password": "admin123"})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewReader(loginBody))
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("login expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var loginResp struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &loginResp)
	if loginResp.Token == "" {
		t.Fatalf("expected non-empty JWT token")
	}

	// 2. Register a new parent customer
	custBody, _ := json.Marshal(models.Customer{
		FullName:     "Sonia Kapoor",
		Phone:        "9111222333",
		WaiverSigned: true,
	})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/customers", bytes.NewReader(custBody))
	req.Header.Set("Authorization", "Bearer "+loginResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create customer expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	var cust models.Customer
	_ = json.Unmarshal(rec.Body.Bytes(), &cust)

	// 3. Issue a combo membership & QR pass
	memBody, _ := json.Marshal(models.Membership{
		CustomerID:    cust.ID,
		PlanID:        "plan_combo_month",
		PaymentMethod: "upi",
	})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/memberships", bytes.NewReader(memBody))
	req.Header.Set("Authorization", "Bearer "+loginResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create membership expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	var mem models.Membership
	_ = json.Unmarshal(rec.Body.Bytes(), &mem)
	if mem.QRToken == "" {
		t.Fatalf("expected QRToken to be generated")
	}

	// 4. Fetch generated QR PNG
	req = httptest.NewRequest(http.MethodGet, "/api/v1/passes/qr.png?token="+mem.QRToken, nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/png" || rec.Body.Len() < 100 {
		t.Fatalf("expected valid QR PNG response, got status=%d len=%d", rec.Code, rec.Body.Len())
	}

	// 5. Scan QR at swimming_pool
	scanBody, _ := json.Marshal(models.ScanRequest{
		QRToken:     mem.QRToken,
		ZoneID:      "swimming_pool",
		Action:      "auto",
		ScannerMode: "webcam",
	})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/access/scan", bytes.NewReader(scanBody))
	req.Header.Set("Authorization", "Bearer "+loginResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("scan expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var scanResp models.ScanResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &scanResp)
	if !scanResp.Allowed || scanResp.ActionTaken != "check_in" {
		t.Fatalf("expected allowed check_in, got %+v", scanResp)
	}

	// 6. Verify Mobile Pass public lookup by phone
	req = httptest.NewRequest(http.MethodGet, "/api/v1/mobile/pass?phone=9111222333", nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("mobile pass expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var mob models.MobilePassResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &mob)
	if mob.Customer.FullName != "Sonia Kapoor" || len(mob.Memberships) != 1 {
		t.Fatalf("unexpected mobile pass response: %+v", mob)
	}
}

func TestAdminCurrencyAndPlanManagement(t *testing.T) {
	srv := setupTestServer(t)

	// 1. Default settings should be INR (₹)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/settings", nil)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("settings GET expected 200, got %d", rec.Code)
	}
	var st models.ArenaSettings
	_ = json.Unmarshal(rec.Body.Bytes(), &st)
	if st.CurrencyCode != "INR" || st.CurrencySymbol != "₹" {
		t.Fatalf("expected default INR (₹), got %+v", st)
	}

	// Login as admin
	loginBody, _ := json.Marshal(map[string]string{"username": "admin", "password": "admin123"})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewReader(loginBody))
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	var loginResp struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &loginResp)

	// 2. Create custom membership plan (Weekend Kids Splash, 7 days, ₹799)
	planBody, _ := json.Marshal(models.MembershipPlan{
		Name:         "Weekend Kids Splash",
		Description:  "7-day kids play + pool weekend combo",
		ZoneAccess:   "both",
		PlanType:     "visit_pack",
		DurationDays: 7,
		TotalVisits:  4,
		PriceCents:   79900,
	})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/plans", bytes.NewReader(planBody))
	req.Header.Set("Authorization", "Bearer "+loginResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create plan expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	var createdPlan models.MembershipPlan
	_ = json.Unmarshal(rec.Body.Bytes(), &createdPlan)
	if createdPlan.Currency != "INR" || createdPlan.DurationDays != 7 || createdPlan.PriceCents != 79900 {
		t.Fatalf("unexpected created plan: %+v", createdPlan)
	}

	// 3. Edit plan price & duration
	editBody, _ := json.Marshal(models.MembershipPlan{
		Name:         "Weekend Kids Splash Pro",
		Description:  "Updated 14-day combo",
		ZoneAccess:   "both",
		PlanType:     "visit_pack",
		DurationDays: 14,
		TotalVisits:  6,
		PriceCents:   119900,
		Active:       true,
	})
	req = httptest.NewRequest(http.MethodPut, "/api/v1/plans/"+createdPlan.ID, bytes.NewReader(editBody))
	req.Header.Set("Authorization", "Bearer "+loginResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("update plan expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var updatedPlan models.MembershipPlan
	_ = json.Unmarshal(rec.Body.Bytes(), &updatedPlan)
	if updatedPlan.DurationDays != 14 || updatedPlan.PriceCents != 119900 {
		t.Fatalf("expected updated duration 14 and price 119900, got %+v", updatedPlan)
	}

	// 4. Update currency to USD ($) via admin settings
	setBody, _ := json.Marshal(models.ArenaSettings{
		ArenaName:      "PlayArena Global",
		CurrencyCode:   "USD",
		CurrencySymbol: "$",
	})
	req = httptest.NewRequest(http.MethodPut, "/api/v1/settings", bytes.NewReader(setBody))
	req.Header.Set("Authorization", "Bearer "+loginResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("update settings expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &st)
	if st.CurrencyCode != "USD" || st.CurrencySymbol != "$" {
		t.Fatalf("expected USD ($), got %+v", st)
	}
}

func TestCustomerAndStaffEditWithSafetyDocs(t *testing.T) {
	srv := setupTestServer(t)

	// Login as admin
	loginBody, _ := json.Marshal(map[string]string{"username": "admin", "password": "admin123"})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewReader(loginBody))
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	var loginResp struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &loginResp)

	// 1. Create customer with photo + Aadhaar copy, then edit via PUT
	custBody, _ := json.Marshal(models.Customer{
		FullName:        "Vikram Singh",
		Phone:           "9888777666",
		AadhaarNumber:   "1234 5678 9012",
		PhotoData:       "data:image/jpeg;base64,PHOTO1",
		AadhaarCopyData: "data:image/jpeg;base64,AADHAAR1",
		WaiverSigned:    true,
	})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/customers", bytes.NewReader(custBody))
	req.Header.Set("Authorization", "Bearer "+loginResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create customer expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	var cust models.Customer
	_ = json.Unmarshal(rec.Body.Bytes(), &cust)

	editCustBody, _ := json.Marshal(models.Customer{
		FullName:        "Vikram Singh Updated",
		Phone:           "9888777666",
		AadhaarNumber:   "1234 5678 9999",
		PhotoData:       "data:image/jpeg;base64,PHOTO2",
		AadhaarCopyData: "data:image/jpeg;base64,AADHAAR2",
		WaiverSigned:    true,
	})
	req = httptest.NewRequest(http.MethodPut, "/api/v1/customers/"+cust.ID, bytes.NewReader(editCustBody))
	req.Header.Set("Authorization", "Bearer "+loginResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("edit customer expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &cust)
	if cust.FullName != "Vikram Singh Updated" || cust.AadhaarNumber != "1234 5678 9999" || cust.PhotoData != "data:image/jpeg;base64,PHOTO2" {
		t.Fatalf("unexpected edited customer: %+v", cust)
	}

	// 2. Create employee with photo + Aadhaar copy, then edit via PUT without changing password
	empBody, _ := json.Marshal(map[string]interface{}{
		"username":          "ravi",
		"full_name":         "Ravi Kumar",
		"phone":             "9777666555",
		"role":              "lifeguard",
		"aadhaar_number":    "4321 8765 1111",
		"photo_data":        "data:image/jpeg;base64,EPHOTO1",
		"aadhaar_copy_data": "data:image/jpeg;base64,EAADHAAR1",
		"password":          "ravi123",
	})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/employees", bytes.NewReader(empBody))
	req.Header.Set("Authorization", "Bearer "+loginResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create employee expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	var emp models.Employee
	_ = json.Unmarshal(rec.Body.Bytes(), &emp)

	editEmpBody, _ := json.Marshal(map[string]interface{}{
		"username":          "ravi",
		"full_name":         "Ravi Kumar Senior",
		"phone":             "9777666000",
		"role":              "maintenance",
		"aadhaar_number":    "4321 8765 2222",
		"photo_data":        "data:image/jpeg;base64,EPHOTO2",
		"aadhaar_copy_data": "data:image/jpeg;base64,EAADHAAR2",
		"active":            true,
		"password":          "",
	})
	req = httptest.NewRequest(http.MethodPut, "/api/v1/employees/"+emp.ID, bytes.NewReader(editEmpBody))
	req.Header.Set("Authorization", "Bearer "+loginResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("edit employee expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &emp)
	if emp.FullName != "Ravi Kumar Senior" || emp.Role != "maintenance" || emp.AadhaarCopyData != "data:image/jpeg;base64,EAADHAAR2" {
		t.Fatalf("unexpected edited employee: %+v", emp)
	}

	// Verify existing password still works after editing employee with blank password
	raviLogin, _ := json.Marshal(map[string]string{"username": "ravi", "password": "ravi123"})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewReader(raviLogin))
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected existing password to remain valid after staff edit, got %d", rec.Code)
	}
}

func TestAuditHistoryRecordingAndFastQuery(t *testing.T) {
	srv := setupTestServer(t)

	// 1. Login generates an auth audit entry
	loginBody, _ := json.Marshal(map[string]string{"username": "admin", "password": "admin123"})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewReader(loginBody))
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	var loginResp struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &loginResp)

	// 2. Register customer + scan QR to generate customer and access audit entries
	custBody, _ := json.Marshal(models.Customer{FullName: "Meera Nair", Phone: "9900112233", WaiverSigned: true})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/customers", bytes.NewReader(custBody))
	req.Header.Set("Authorization", "Bearer "+loginResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)

	scanBody, _ := json.Marshal(models.ScanRequest{QRToken: "PA-1001-POOL-PLAY", ZoneID: "swimming_pool", Action: "auto"})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/access/scan", bytes.NewReader(scanBody))
	req.Header.Set("Authorization", "Bearer "+loginResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)

	// 3. Query audit by keyword "Meera"
	req = httptest.NewRequest(http.MethodGet, "/api/v1/audit?q=Meera", nil)
	req.Header.Set("Authorization", "Bearer "+loginResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("audit query expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var meeraLogs []models.AuditLog
	_ = json.Unmarshal(rec.Body.Bytes(), &meeraLogs)
	if len(meeraLogs) != 1 || meeraLogs[0].EntityType != "customer" {
		t.Fatalf("expected 1 customer audit log for Meera, got %+v", meeraLogs)
	}

	// 4. Query audit by comma-separated entity_type "access,auth" and actor "admin"
	req = httptest.NewRequest(http.MethodGet, "/api/v1/audit?entity_type=access,auth&actor=admin", nil)
	req.Header.Set("Authorization", "Bearer "+loginResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("filtered audit query expected 200, got %d", rec.Code)
	}
	var combined []models.AuditLog
	_ = json.Unmarshal(rec.Body.Bytes(), &combined)
	if len(combined) < 2 {
		t.Fatalf("expected at least 2 audit logs (auth + access), got %d", len(combined))
	}
}

func TestWalkInBillingAndFinancialAudit(t *testing.T) {
	srv := setupTestServer(t)

	// Login as desk
	loginBody, _ := json.Marshal(map[string]string{"username": "desk", "password": "desk123"})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewReader(loginBody))
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	var loginResp struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &loginResp)

	// 1. Reject walk-in with 0 kid names
	badWalkIn, _ := json.Marshal(models.WalkInEntry{
		GuardianName:  "Ramesh Gupta",
		GuardianPhone: "9811122233",
		KidsNames:     []string{},
		KidsCount:     2,
		ZoneAccess:    "kids_play",
	})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/walkins", bytes.NewReader(badWalkIn))
	req.Header.Set("Authorization", "Bearer "+loginResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 when 0 kid names provided, got %d", rec.Code)
	}

	// 2. Valid walk-in: 1 guardian + 2 kids for "both" zones (default ₹449 * 2 = ₹898 => 89800)
	goodWalkIn, _ := json.Marshal(models.WalkInEntry{
		GuardianName:  "Ramesh Gupta",
		GuardianPhone: "9811122233",
		KidsNames:     []string{"Aryan", "Diya"},
		KidsCount:     2,
		ZoneAccess:    "both",
		PaymentMethod: "upi",
		WaiverSigned:  true,
	})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/walkins", bytes.NewReader(goodWalkIn))
	req.Header.Set("Authorization", "Bearer "+loginResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 for walk-in entry, got %d: %s", rec.Code, rec.Body.String())
	}
	var wi models.WalkInEntry
	_ = json.Unmarshal(rec.Body.Bytes(), &wi)
	if wi.TotalCents != 89800 || wi.KidsCount != 2 || wi.BillNumber == "" {
		t.Fatalf("unexpected walk-in bill: %+v", wi)
	}

	// 3. Verify zone occupancy includes the 2 walk-in kids in both zones
	req = httptest.NewRequest(http.MethodGet, "/api/v1/zones", nil)
	req.Header.Set("Authorization", "Bearer "+loginResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	var zones []models.Zone
	_ = json.Unmarshal(rec.Body.Bytes(), &zones)
	for _, z := range zones {
		if z.CurrentOccupancy != 2 {
			t.Fatalf("expected zone %s occupancy 2 from walk-in, got %d", z.ID, z.CurrentOccupancy)
		}
	}

	// 4. Sign in as admin to inspect Financial Audit Report & Audit History (restricted to admin)
	adminLoginBody, _ := json.Marshal(map[string]string{"username": "admin", "password": "admin123"})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewReader(adminLoginBody))
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	var adminResp struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &adminResp)

	// Verify Financial Audit Report (daily, weekly, monthly, yearly) includes seeded memberships (499800) + walk-in (89800) = 589600
	for _, period := range []string{"daily", "weekly", "monthly", "yearly"} {
		req = httptest.NewRequest(http.MethodGet, "/api/v1/finance/report?period="+period, nil)
		req.Header.Set("Authorization", "Bearer "+adminResp.Token)
		rec = httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("finance report (%s) expected 200, got %d: %s", period, rec.Code, rec.Body.String())
		}
		var rep models.FinanceReport
		_ = json.Unmarshal(rec.Body.Bytes(), &rep)
		if rep.TodayCents != 589600 || rep.WeekCents != 589600 || rep.MonthCents != 589600 || rep.YearCents != 589600 {
			t.Fatalf("period %s unexpected totals: %+v", period, rep)
		}
		if len(rep.Buckets) == 0 || rep.Buckets[0].WalkInKidsCount != 2 {
			t.Fatalf("period %s expected walk-in kids count 2 in bucket, got %+v", period, rep.Buckets)
		}
	}

	// 5. Front desk checks out walk-in and admin verifies audit history recorded both walkin create & checkout
	req = httptest.NewRequest(http.MethodPost, "/api/v1/walkins/"+wi.ID+"/checkout", nil)
	req.Header.Set("Authorization", "Bearer "+loginResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("walk-in checkout expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodGet, "/api/v1/audit?entity_type=walkin", nil)
	req.Header.Set("Authorization", "Bearer "+adminResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	var aud []models.AuditLog
	_ = json.Unmarshal(rec.Body.Bytes(), &aud)
	if len(aud) != 2 {
		t.Fatalf("expected 2 walkin audit entries (create + checkout), got %d", len(aud))
	}
}

func TestPercentageDiscountsOnWalkInAndMembership(t *testing.T) {
	srv := setupTestServer(t)

	loginBody, _ := json.Marshal(map[string]string{"username": "desk", "password": "desk123"})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewReader(loginBody))
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	var loginResp struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &loginResp)

	// 1. Walk-in with 2 kids @ ₹449 (89800 paise) and 10% discount => 8980 discount, 80820 total
	wiBody, _ := json.Marshal(models.WalkInEntry{
		GuardianName:    "Anil Verma",
		GuardianPhone:   "9822001122",
		KidsNames:       []string{"Kabir", "Mira"},
		KidsCount:       2,
		ZoneAccess:      "both",
		DiscountPercent: 10,
		PaymentMethod:   "upi",
		WaiverSigned:    true,
	})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/walkins", bytes.NewReader(wiBody))
	req.Header.Set("Authorization", "Bearer "+loginResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("walkin expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	var wi models.WalkInEntry
	_ = json.Unmarshal(rec.Body.Bytes(), &wi)
	if wi.DiscountPercent != 10 || wi.DiscountCents != 8980 || wi.TotalCents != 80820 {
		t.Fatalf("expected 10%% discount (8980 off -> 80820), got %+v", wi)
	}

	// 2. Membership @ ₹2,999 (299900 paise) with 20% discount => 239920 paid
	memBody, _ := json.Marshal(models.Membership{
		CustomerID:      "cust_priya",
		PlanID:          "plan_combo_month",
		DiscountPercent: 20,
		PaymentMethod:   "card",
	})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/memberships", bytes.NewReader(memBody))
	req.Header.Set("Authorization", "Bearer "+loginResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("membership expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	var mem models.Membership
	_ = json.Unmarshal(rec.Body.Bytes(), &mem)
	if mem.DiscountPercent != 20 || mem.AmountPaidCents != 239920 {
		t.Fatalf("expected 20%% discount (239920 paid), got %+v", mem)
	}
}

func TestCenterProfileFacilitiesAndExpensesFinanceAudit(t *testing.T) {
	srv := setupTestServer(t)

	loginBody, _ := json.Marshal(map[string]string{"username": "admin", "password": "admin123"})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewReader(loginBody))
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	var loginResp struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &loginResp)

	// 1. Update center name, address, phone
	setBody, _ := json.Marshal(models.ArenaSettings{
		ArenaName:            "Sunrise Sports & Play Club",
		ArenaAddress:         "88 Lake View Road, Bengaluru",
		ArenaPhone:           "+91 80 4123 9999",
		CurrencyCode:         "INR",
		CurrencySymbol:       "₹",
		WalkInKidsPriceCents: 24900,
		WalkInPoolPriceCents: 29900,
		WalkInBothPriceCents: 44900,
	})
	req = httptest.NewRequest(http.MethodPut, "/api/v1/settings", bytes.NewReader(setBody))
	req.Header.Set("Authorization", "Bearer "+loginResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("settings update expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var savedSet models.ArenaSettings
	_ = json.Unmarshal(rec.Body.Bytes(), &savedSet)
	if savedSet.ArenaName != "Sunrise Sports & Play Club" || savedSet.ArenaAddress != "88 Lake View Road, Bengaluru" {
		t.Fatalf("unexpected settings: %+v", savedSet)
	}

	// 2. Admin adds a dynamic facility ("Trampoline Park") with custom walk-in rate ₹350 (35000 paise)
	zoneBody, _ := json.Marshal(models.Zone{
		Name:             "Trampoline Park",
		Description:      "Foam pit & trampolines",
		WalkInPriceCents: 35000,
		MaxCapacity:      30,
		Status:           "open",
	})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/zones", bytes.NewReader(zoneBody))
	req.Header.Set("Authorization", "Bearer "+loginResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create zone expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	var createdZone models.Zone
	_ = json.Unmarshal(rec.Body.Bytes(), &createdZone)
	if createdZone.ID != "trampoline_park" || createdZone.WalkInPriceCents != 35000 {
		t.Fatalf("unexpected created zone: %+v", createdZone)
	}

	// 3. Issue a walk-in for the new custom facility (2 kids @ ₹350 = ₹700 = 70000 paise)
	wiBody, _ := json.Marshal(models.WalkInEntry{
		GuardianName:  "Vikram Rao",
		GuardianPhone: "9811223344",
		KidsNames:     []string{"Aarav", "Kabir"},
		KidsCount:     2,
		ZoneAccess:    "trampoline_park",
		PaymentMethod: "upi",
		WaiverSigned:  true,
	})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/walkins", bytes.NewReader(wiBody))
	req.Header.Set("Authorization", "Bearer "+loginResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("custom facility walkin expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	var wi models.WalkInEntry
	_ = json.Unmarshal(rec.Body.Bytes(), &wi)
	if wi.TotalCents != 70000 {
		t.Fatalf("expected walkin total 70000, got %+v", wi)
	}

	// 4. Create a membership payment (plan_combo_month = ₹2,999 = 299900 paise)
	memBody, _ := json.Marshal(models.Membership{
		CustomerID:    "cust_priya",
		PlanID:        "plan_combo_month",
		PaymentMethod: "card",
	})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/memberships", bytes.NewReader(memBody))
	req.Header.Set("Authorization", "Bearer "+loginResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("membership expected 201, got %d: %s", rec.Code, rec.Body.String())
	}

	// 5. Record employee salary + utility expense
	salBody, _ := json.Marshal(models.Expense{
		Category:      "salary",
		EmployeeID:    "emp_desk",
		Title:         "Front Desk Monthly Salary",
		AmountCents:   2200000,
		PaymentMethod: "bank_transfer",
	})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/expenses", bytes.NewReader(salBody))
	req.Header.Set("Authorization", "Bearer "+loginResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("salary expense expected 201, got %d: %s", rec.Code, rec.Body.String())
	}

	utilBody, _ := json.Marshal(models.Expense{
		Category:      "utilities",
		Title:         "Pool Filtration & Power",
		AmountCents:   500000,
		PaymentMethod: "upi",
	})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/expenses", bytes.NewReader(utilBody))
	req.Header.Set("Authorization", "Bearer "+loginResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("utility expense expected 201, got %d: %s", rec.Code, rec.Body.String())
	}

	// 6. Verify finance report considers memberships + walk-ins AND salaries + expenses + net
	req = httptest.NewRequest(http.MethodGet, "/api/v1/finance/report?period=monthly", nil)
	req.Header.Set("Authorization", "Bearer "+loginResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("finance report expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var report models.FinanceReport
	_ = json.Unmarshal(rec.Body.Bytes(), &report)
	if report.TodayExpensesCents != 2700000 || report.MonthExpensesCents != 2700000 {
		t.Fatalf("expected expenses 2700000, got today=%d month=%d", report.TodayExpensesCents, report.MonthExpensesCents)
	}
	if report.TodayCents < 369900 {
		t.Fatalf("expected today revenue to include walkin (70000) + membership (299900) >= 369900, got %d", report.TodayCents)
	}
	if report.TodayNetCents != report.TodayCents-report.TodayExpensesCents {
		t.Fatalf("expected net=%d, got %d", report.TodayCents-report.TodayExpensesCents, report.TodayNetCents)
	}
	if report.ByExpenseCategory["salary"] != 2200000 || report.ByExpenseCategory["utilities"] != 500000 {
		t.Fatalf("unexpected expense categories: %+v", report.ByExpenseCategory)
	}
}

func TestRoleBasedAccessControl(t *testing.T) {
	srv := setupTestServer(t)

	login := func(user, pass string) (string, []string, string) {
		body, _ := json.Marshal(map[string]string{"username": user, "password": pass})
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewReader(body))
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("login %s failed (%d): %s", user, rec.Code, rec.Body.String())
		}
		var resp struct {
			Token       string   `json:"token"`
			AllowedTabs []string `json:"allowed_tabs"`
			DefaultTab  string   `json:"default_tab"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &resp)
		return resp.Token, resp.AllowedTabs, resp.DefaultTab
	}

	call := func(method, path, token string, body interface{}) int {
		var rdr *bytes.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rdr = bytes.NewReader(b)
		} else {
			rdr = bytes.NewReader(nil)
		}
		req := httptest.NewRequest(method, path, rdr)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec.Code
	}

	// 1. Admin gets all 11 tabs & can access finance/audit/admin
	adminTok, adminTabs, adminDef := login("admin", "admin123")
	if len(adminTabs) != 11 || adminDef != "dashboard" {
		t.Fatalf("expected admin 11 tabs default dashboard, got %v default=%s", adminTabs, adminDef)
	}
	if code := call(http.MethodGet, "/api/v1/finance/report", adminTok, nil); code != http.StatusOK {
		t.Fatalf("admin finance report expected 200, got %d", code)
	}

	// 2. Front Desk gets only 7 reception tabs (including parties + food) & is blocked from finance, audit, maintenance, admin write
	deskTok, deskTabs, deskDef := login("desk", "desk123")
	if len(deskTabs) != 7 || deskDef != "dashboard" {
		t.Fatalf("expected front_desk 7 tabs default dashboard, got %v default=%s", deskTabs, deskDef)
	}
	for _, blocked := range []string{"/api/v1/finance/report", "/api/v1/expenses", "/api/v1/audit", "/api/v1/maintenance/tasks", "/api/v1/employees"} {
		if code := call(http.MethodGet, blocked, deskTok, nil); code != http.StatusForbidden {
			t.Fatalf("front_desk GET %s expected 403, got %d", blocked, code)
		}
	}
	if code := call(http.MethodGet, "/api/v1/customers", deskTok, nil); code != http.StatusOK {
		t.Fatalf("front_desk GET /customers expected 200, got %d", code)
	}

	// 3. Maintenance gets only dashboard + maintenance, defaults to maintenance, blocked from walkins/customers/finance/audit/access
	maintTok, maintTabs, maintDef := login("maint", "maint123")
	if len(maintTabs) != 2 || maintDef != "maintenance" {
		t.Fatalf("expected maintenance 2 tabs default maintenance, got %v default=%s", maintTabs, maintDef)
	}
	if code := call(http.MethodGet, "/api/v1/maintenance/tasks", maintTok, nil); code != http.StatusOK {
		t.Fatalf("maintenance GET /maintenance/tasks expected 200, got %d", code)
	}
	for _, blocked := range []string{"/api/v1/customers", "/api/v1/walkins", "/api/v1/memberships", "/api/v1/finance/report", "/api/v1/audit", "/api/v1/access/logs"} {
		if code := call(http.MethodGet, blocked, maintTok, nil); code != http.StatusForbidden {
			t.Fatalf("maintenance GET %s expected 403, got %d", blocked, code)
		}
	}
	// Maintenance GET /employees returns redacted salaries (0)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/employees", nil)
	req.Header.Set("Authorization", "Bearer "+maintTok)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("maintenance GET /employees expected 200, got %d", rec.Code)
	}
	var redacted []models.Employee
	_ = json.Unmarshal(rec.Body.Bytes(), &redacted)
	if len(redacted) == 0 || redacted[0].MonthlySalaryCents != 0 || redacted[0].Email != "" {
		t.Fatalf("expected redacted employee list for maintenance, got %+v", redacted)
	}

	// 4. Lifeguard gets only dashboard + scanner, defaults to scanner, blocked from finance/audit/maintenance/customers/walkins
	guardTok, guardTabs, guardDef := login("lifeguard", "guard123")
	if len(guardTabs) != 2 || guardDef != "scanner" {
		t.Fatalf("expected lifeguard 2 tabs default scanner, got %v default=%s", guardTabs, guardDef)
	}
	if code := call(http.MethodGet, "/api/v1/access/occupants", guardTok, nil); code != http.StatusOK {
		t.Fatalf("lifeguard GET /access/occupants expected 200, got %d", code)
	}
	for _, blocked := range []string{"/api/v1/customers", "/api/v1/walkins", "/api/v1/maintenance/tasks", "/api/v1/finance/report", "/api/v1/audit", "/api/v1/employees"} {
		if code := call(http.MethodGet, blocked, guardTok, nil); code != http.StatusForbidden {
			t.Fatalf("lifeguard GET %s expected 403, got %d", blocked, code)
		}
	}
}

func TestFacilityDeleteAndClosedWalkInExclusion(t *testing.T) {
	srv := setupTestServer(t)

	loginBody, _ := json.Marshal(map[string]string{"username": "admin", "password": "admin123"})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewReader(loginBody))
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	var adminResp struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &adminResp)

	// 1. Create a facility, verify walk-in succeeds when open
	zBody, _ := json.Marshal(models.Zone{Name: "Laser Tag", WalkInPriceCents: 39900, MaxCapacity: 20, Status: "open"})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/zones", bytes.NewReader(zBody))
	req.Header.Set("Authorization", "Bearer "+adminResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create zone expected 201, got %d: %s", rec.Code, rec.Body.String())
	}

	// 2. Close Laser Tag; walk-in to closed facility or "both" combo must be rejected
	updBody, _ := json.Marshal(models.Zone{Name: "Laser Tag", WalkInPriceCents: 39900, MaxCapacity: 20, Status: "closed"})
	req = httptest.NewRequest(http.MethodPut, "/api/v1/zones/laser_tag", bytes.NewReader(updBody))
	req.Header.Set("Authorization", "Bearer "+adminResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("close zone expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	wiClosed, _ := json.Marshal(models.WalkInEntry{
		GuardianName: "Nina Roy", GuardianPhone: "9899001122",
		KidsNames: []string{"Tara"}, KidsCount: 1, ZoneAccess: "laser_tag", PaymentMethod: "upi", WaiverSigned: true,
	})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/walkins", bytes.NewReader(wiClosed))
	req.Header.Set("Authorization", "Bearer "+adminResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("walk-in to closed zone expected 400, got %d: %s", rec.Code, rec.Body.String())
	}

	// 3. Delete Laser Tag (and also test front desk cannot delete)
	deskBody, _ := json.Marshal(map[string]string{"username": "desk", "password": "desk123"})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewReader(deskBody))
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	var deskResp struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &deskResp)

	req = httptest.NewRequest(http.MethodDelete, "/api/v1/zones/laser_tag", nil)
	req.Header.Set("Authorization", "Bearer "+deskResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("front_desk delete zone expected 403, got %d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodDelete, "/api/v1/zones/laser_tag", nil)
	req.Header.Set("Authorization", "Bearer "+adminResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("admin delete zone expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	// 4. Verify deleted facility is gone from /api/v1/zones
	req = httptest.NewRequest(http.MethodGet, "/api/v1/zones", nil)
	req.Header.Set("Authorization", "Bearer "+adminResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	var zones []models.Zone
	_ = json.Unmarshal(rec.Body.Bytes(), &zones)
	for _, z := range zones {
		if z.ID == "laser_tag" {
			t.Fatalf("expected laser_tag to be deleted from zones list")
		}
	}
}

func TestMembershipDisabledWhenFacilityClosedOrRemoved(t *testing.T) {
	srv := setupTestServer(t)

	loginBody, _ := json.Marshal(map[string]string{"username": "admin", "password": "admin123"})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewReader(loginBody))
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	var adminResp struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &adminResp)

	// 1. Add facility "Splash Zone", linked plan, and active membership
	zBody, _ := json.Marshal(models.Zone{Name: "Splash Zone", WalkInPriceCents: 29900, MaxCapacity: 25, Status: "open"})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/zones", bytes.NewReader(zBody))
	req.Header.Set("Authorization", "Bearer "+adminResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create zone expected 201, got %d: %s", rec.Code, rec.Body.String())
	}

	pBody, _ := json.Marshal(models.MembershipPlan{
		Name: "Splash Unlimited", ZoneAccess: "splash_zone", PlanType: "unlimited", DurationDays: 30, PriceCents: 199900,
	})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/plans", bytes.NewReader(pBody))
	req.Header.Set("Authorization", "Bearer "+adminResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create plan expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	var plan models.MembershipPlan
	_ = json.Unmarshal(rec.Body.Bytes(), &plan)

	mBody, _ := json.Marshal(models.Membership{CustomerID: "cust_priya", PlanID: plan.ID, PaymentMethod: "upi"})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/memberships", bytes.NewReader(mBody))
	req.Header.Set("Authorization", "Bearer "+adminResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create membership expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	var mem models.Membership
	_ = json.Unmarshal(rec.Body.Bytes(), &mem)

	// 2. Close Splash Zone -> plan omitted from active plans, membership becomes disabled, cannot issue or renew
	closeBody, _ := json.Marshal(models.Zone{Name: "Splash Zone", WalkInPriceCents: 29900, MaxCapacity: 25, Status: "closed"})
	req = httptest.NewRequest(http.MethodPut, "/api/v1/zones/splash_zone", bytes.NewReader(closeBody))
	req.Header.Set("Authorization", "Bearer "+adminResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("close zone expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodGet, "/api/v1/plans", nil)
	req.Header.Set("Authorization", "Bearer "+adminResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	var activePlans []models.MembershipPlan
	_ = json.Unmarshal(rec.Body.Bytes(), &activePlans)
	for _, ap := range activePlans {
		if ap.ID == plan.ID {
			t.Fatalf("expected plan %s to be hidden/disabled when splash_zone is closed", plan.ID)
		}
	}

	req = httptest.NewRequest(http.MethodGet, "/api/v1/memberships?customer_id=cust_priya", nil)
	req.Header.Set("Authorization", "Bearer "+adminResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	var list []models.Membership
	_ = json.Unmarshal(rec.Body.Bytes(), &list)
	foundDisabled := false
	for _, item := range list {
		if item.ID == mem.ID {
			if item.Status != "disabled" {
				t.Fatalf("expected membership status 'disabled' after facility closed, got %s", item.Status)
			}
			foundDisabled = true
		}
	}
	if !foundDisabled {
		t.Fatalf("expected membership %s in list", mem.ID)
	}

	// Issuing or renewing while facility is closed must be rejected
	req = httptest.NewRequest(http.MethodPost, "/api/v1/memberships", bytes.NewReader(mBody))
	req.Header.Set("Authorization", "Bearer "+adminResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("create membership on closed facility expected 400, got %d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodPost, "/api/v1/memberships/"+mem.ID+"/renew", bytes.NewReader([]byte(`{"add_visits":0,"amount_cents":199900,"payment_method":"upi"}`)))
	req.Header.Set("Authorization", "Bearer "+adminResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("renew disabled membership expected 400, got %d", rec.Code)
	}

	// 3. Re-open Splash Zone -> non-expired membership returns to 'active'
	openBody, _ := json.Marshal(models.Zone{Name: "Splash Zone", WalkInPriceCents: 29900, MaxCapacity: 25, Status: "open"})
	req = httptest.NewRequest(http.MethodPut, "/api/v1/zones/splash_zone", bytes.NewReader(openBody))
	req.Header.Set("Authorization", "Bearer "+adminResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("reopen zone expected 200, got %d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/v1/memberships?customer_id=cust_priya", nil)
	req.Header.Set("Authorization", "Bearer "+adminResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	_ = json.Unmarshal(rec.Body.Bytes(), &list)
	for _, item := range list {
		if item.ID == mem.ID && item.Status != "active" {
			t.Fatalf("expected membership to return to 'active' when reopened, got %s", item.Status)
		}
	}

	// 4. Delete Splash Zone -> membership becomes permanently 'disabled'
	req = httptest.NewRequest(http.MethodDelete, "/api/v1/zones/splash_zone", nil)
	req.Header.Set("Authorization", "Bearer "+adminResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("delete zone expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodGet, "/api/v1/memberships?customer_id=cust_priya", nil)
	req.Header.Set("Authorization", "Bearer "+adminResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	_ = json.Unmarshal(rec.Body.Bytes(), &list)
	for _, item := range list {
		if item.ID == mem.ID && item.Status != "disabled" {
			t.Fatalf("expected membership status 'disabled' after facility deleted, got %s", item.Status)
		}
	}

	// 5. Delete membership & plan: plan delete blocked while membership exists, allowed once membership is deleted
	req = httptest.NewRequest(http.MethodDelete, "/api/v1/plans/"+plan.ID, nil)
	req.Header.Set("Authorization", "Bearer "+adminResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("delete referenced plan expected 400, got %d: %s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodDelete, "/api/v1/memberships/"+mem.ID, nil)
	req.Header.Set("Authorization", "Bearer "+adminResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("delete membership expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodDelete, "/api/v1/plans/"+plan.ID, nil)
	req.Header.Set("Authorization", "Bearer "+adminResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("delete plan after removing passes expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestMultiFacilityMembershipAndMemberDelete(t *testing.T) {
	srv := setupTestServer(t)

	loginBody, _ := json.Marshal(map[string]string{"username": "admin", "password": "admin123"})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewReader(loginBody))
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	var adminResp struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &adminResp)

	// 1. Add facility "Trampoline Zone" and create multi-facility plan linked to swimming_pool + trampoline_zone
	zBody, _ := json.Marshal(models.Zone{Name: "Trampoline Zone", WalkInPriceCents: 35000, MaxCapacity: 25, Status: "open"})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/zones", bytes.NewReader(zBody))
	req.Header.Set("Authorization", "Bearer "+adminResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create zone expected 201, got %d: %s", rec.Code, rec.Body.String())
	}

	pBody, _ := json.Marshal(models.MembershipPlan{
		Name: "Pool + Trampoline VIP", ZoneAccess: "swimming_pool,trampoline_zone", PlanType: "unlimited", DurationDays: 30, PriceCents: 349900,
	})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/plans", bytes.NewReader(pBody))
	req.Header.Set("Authorization", "Bearer "+adminResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create multi-facility plan expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	var plan models.MembershipPlan
	_ = json.Unmarshal(rec.Body.Bytes(), &plan)

	// 2. Register member Kiran and issue pass on multi-facility plan
	cBody, _ := json.Marshal(models.Customer{FullName: "Kiran Rao", Phone: "9900112233", WaiverSigned: true})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/customers", bytes.NewReader(cBody))
	req.Header.Set("Authorization", "Bearer "+adminResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	var cust models.Customer
	_ = json.Unmarshal(rec.Body.Bytes(), &cust)

	mBody, _ := json.Marshal(models.Membership{CustomerID: cust.ID, PlanID: plan.ID, PaymentMethod: "upi"})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/memberships", bytes.NewReader(mBody))
	req.Header.Set("Authorization", "Bearer "+adminResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("issue multi-facility pass expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	var mem models.Membership
	_ = json.Unmarshal(rec.Body.Bytes(), &mem)

	// 3. Scan at trampoline_zone (granted), check out, scan at kids_play (denied!)
	scanIn, _ := json.Marshal(models.ScanRequest{QRToken: mem.QRToken, ZoneID: "trampoline_zone", Action: "check_in"})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/access/scan", bytes.NewReader(scanIn))
	req.Header.Set("Authorization", "Bearer "+adminResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	var sr models.ScanResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &sr)
	if !sr.Allowed {
		t.Fatalf("expected QR scan granted at trampoline_zone, got %+v", sr)
	}

	scanOut, _ := json.Marshal(models.ScanRequest{QRToken: mem.QRToken, ZoneID: "trampoline_zone", Action: "check_out"})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/access/scan", bytes.NewReader(scanOut))
	req.Header.Set("Authorization", "Bearer "+adminResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)

	scanKids, _ := json.Marshal(models.ScanRequest{QRToken: mem.QRToken, ZoneID: "kids_play", Action: "check_in"})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/access/scan", bytes.NewReader(scanKids))
	req.Header.Set("Authorization", "Bearer "+adminResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	_ = json.Unmarshal(rec.Body.Bytes(), &sr)
	if sr.Allowed {
		t.Fatalf("expected QR scan denied at kids_play (not in linked facilities)")
	}

	// 4. Put trampoline_zone in maintenance -> plan MUST NOT appear in new membership selection (/api/v1/plans)
	maintBody, _ := json.Marshal(models.Zone{Name: "Trampoline Zone", WalkInPriceCents: 35000, MaxCapacity: 25, Status: "maintenance"})
	req = httptest.NewRequest(http.MethodPut, "/api/v1/zones/trampoline_zone", bytes.NewReader(maintBody))
	req.Header.Set("Authorization", "Bearer "+adminResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)

	req = httptest.NewRequest(http.MethodGet, "/api/v1/plans", nil)
	req.Header.Set("Authorization", "Bearer "+adminResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	var openPlans []models.MembershipPlan
	_ = json.Unmarshal(rec.Body.Bytes(), &openPlans)
	for _, op := range openPlans {
		if op.ID == plan.ID {
			t.Fatalf("expected multi-facility plan %s hidden when one linked facility is in maintenance", plan.ID)
		}
	}

	// Reopen trampoline_zone -> plan returns to new membership selection
	openBody, _ := json.Marshal(models.Zone{Name: "Trampoline Zone", WalkInPriceCents: 35000, MaxCapacity: 25, Status: "open"})
	req = httptest.NewRequest(http.MethodPut, "/api/v1/zones/trampoline_zone", bytes.NewReader(openBody))
	req.Header.Set("Authorization", "Bearer "+adminResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)

	req = httptest.NewRequest(http.MethodGet, "/api/v1/plans", nil)
	req.Header.Set("Authorization", "Bearer "+adminResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	_ = json.Unmarshal(rec.Body.Bytes(), &openPlans)
	foundPlan := false
	for _, op := range openPlans {
		if op.ID == plan.ID {
			foundPlan = true
		}
	}
	if !foundPlan {
		t.Fatalf("expected multi-facility plan %s visible again when all linked facilities are open", plan.ID)
	}

	// 5. Delete member (customer) cleanly
	req = httptest.NewRequest(http.MethodDelete, "/api/v1/customers/"+cust.ID, nil)
	req.Header.Set("Authorization", "Bearer "+adminResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("delete customer expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	req = httptest.NewRequest(http.MethodGet, "/api/v1/customers/"+cust.ID, nil)
	req.Header.Set("Authorization", "Bearer "+adminResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected deleted customer 404, got %d", rec.Code)
	}
}

func assertValidZippedExcel(t *testing.T, zipBytes []byte, wantSubstring string) {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
	if err != nil {
		t.Fatalf("outer zip invalid: %v", err)
	}
	if len(zr.File) != 1 || !strings.HasSuffix(zr.File[0].Name, ".xlsx") {
		t.Fatalf("expected 1 .xlsx entry inside zip, got %d", len(zr.File))
	}
	rc, err := zr.File[0].Open()
	if err != nil {
		t.Fatalf("open xlsx inside zip: %v", err)
	}
	xlsxBytes, err := io.ReadAll(rc)
	_ = rc.Close()
	if err != nil {
		t.Fatalf("read xlsx inside zip: %v", err)
	}
	xr, err := zip.NewReader(bytes.NewReader(xlsxBytes), int64(len(xlsxBytes)))
	if err != nil {
		t.Fatalf("inner xlsx is not valid OOXML zip: %v", err)
	}
	var foundSheet bool
	for _, f := range xr.File {
		if f.Name == "xl/worksheets/sheet1.xml" {
			foundSheet = true
			sr, _ := f.Open()
			sb, _ := io.ReadAll(sr)
			_ = sr.Close()
			if wantSubstring != "" && !strings.Contains(string(sb), wantSubstring) {
				t.Fatalf("expected %q inside sheet1.xml, got %s", wantSubstring, string(sb))
			}
		}
	}
	if !foundSheet {
		t.Fatalf("expected xl/worksheets/sheet1.xml inside xlsx")
	}
}

func TestAuditRetentionZippedExcelExportCleanupAndEmail(t *testing.T) {
	srv := setupTestServer(t)
	ctx := context.Background()

	// Seed one audit entry older than 1 month (45 days ago) and one recent entry (1 day ago)
	oldTime := time.Now().UTC().AddDate(0, 0, -45).Format(time.RFC3339)
	recentTime := time.Now().UTC().AddDate(0, 0, -1).Format(time.RFC3339)
	if err := srv.store.RecordAudit(ctx, models.AuditLog{
		ID: "aud_old_45d", ActorUsername: "admin", ActorRole: "admin", Action: "create",
		EntityType: "customer", EntityID: "cust_legacy", Summary: "Legacy Member Event 45d",
		CreatedAt: oldTime,
	}); err != nil {
		t.Fatalf("record old audit: %v", err)
	}
	if err := srv.store.RecordAudit(ctx, models.AuditLog{
		ID: "aud_recent_1d", ActorUsername: "desk", ActorRole: "front_desk", Action: "create",
		EntityType: "walkin", EntityID: "walk_recent", Summary: "Recent Walk-In 1d",
		CreatedAt: recentTime,
	}); err != nil {
		t.Fatalf("record recent audit: %v", err)
	}

	loginBody, _ := json.Marshal(map[string]string{"username": "admin", "password": "admin123"})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewReader(loginBody))
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	var adminResp struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &adminResp)

	// 1. Archive logs older than 1 month
	req = httptest.NewRequest(http.MethodPost, "/api/v1/audit/archive", nil)
	req.Header.Set("Authorization", "Bearer "+adminResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("archive expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	// Verify old log moved out of active into archived, while recent log remains active
	req = httptest.NewRequest(http.MethodGet, "/api/v1/audit?scope=active&q=Legacy", nil)
	req.Header.Set("Authorization", "Bearer "+adminResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	var activeMatch []models.AuditLog
	_ = json.Unmarshal(rec.Body.Bytes(), &activeMatch)
	if len(activeMatch) != 0 {
		t.Fatalf("expected old audit log archived out of active scope, found %d", len(activeMatch))
	}

	req = httptest.NewRequest(http.MethodGet, "/api/v1/audit?scope=archived", nil)
	req.Header.Set("Authorization", "Bearer "+adminResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	var archLogs []models.AuditLog
	_ = json.Unmarshal(rec.Body.Bytes(), &archLogs)
	if len(archLogs) != 1 || archLogs[0].ID != "aud_old_45d" {
		t.Fatalf("expected 1 archived log aud_old_45d, got %+v", archLogs)
	}

	// 2. Cleanup BEFORE exporting must be rejected
	req = httptest.NewRequest(http.MethodPost, "/api/v1/audit/cleanup", nil)
	req.Header.Set("Authorization", "Bearer "+adminResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("cleanup before export expected 400, got %d: %s", rec.Code, rec.Body.String())
	}

	// 3. Export old archived logs to zipped Excel (.xlsx inside .zip)
	req = httptest.NewRequest(http.MethodGet, "/api/v1/audit/export-zip?scope=archived", nil)
	req.Header.Set("Authorization", "Bearer "+adminResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/zip" {
		t.Fatalf("export zip failed (%d, ct=%s): %s", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}
	assertValidZippedExcel(t, rec.Body.Bytes(), "Legacy Member Event 45d")

	// 4. Cleanup AFTER exporting succeeds and deletes archived rows
	req = httptest.NewRequest(http.MethodPost, "/api/v1/audit/cleanup", nil)
	req.Header.Set("Authorization", "Bearer "+adminResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("cleanup after export expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodGet, "/api/v1/audit?scope=archived", nil)
	req.Header.Set("Authorization", "Bearer "+adminResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	_ = json.Unmarshal(rec.Body.Bytes(), &archLogs)
	if len(archLogs) != 0 {
		t.Fatalf("expected archived logs cleaned up to 0, got %d", len(archLogs))
	}

	// 5. Periodic / manual email delivery of zipped Excel report
	var capturedTo, capturedAttach string
	var capturedZip []byte
	srv.SetMailSenderForTest(func(cfg exporter.SMTPConfig, to, subject, body, attachName string, zipData []byte) error {
		capturedTo = to
		capturedAttach = attachName
		capturedZip = append([]byte(nil), zipData...)
		return nil
	})

	setBody, _ := json.Marshal(models.ArenaSettings{
		ArenaName:           "PlayArena Center",
		AuditEmailEnabled:   true,
		AuditEmailTo:        "owner@playarena.in",
		AuditEmailFrequency: "daily",
		SMTPHost:            "smtp.example.com",
		SMTPPort:            587,
		SMTPFrom:            "noreply@playarena.in",
	})
	req = httptest.NewRequest(http.MethodPut, "/api/v1/settings", bytes.NewReader(setBody))
	req.Header.Set("Authorization", "Bearer "+adminResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("save email settings expected 200, got %d: %s", rec.Code, rec.Body.String())
	}

	srv.RunAuditMaintenanceTick(ctx)
	if capturedTo != "owner@playarena.in" || !strings.HasSuffix(capturedAttach, ".zip") {
		t.Fatalf("expected periodic email sent to owner@playarena.in with .zip attachment, got to=%s attach=%s", capturedTo, capturedAttach)
	}
	assertValidZippedExcel(t, capturedZip, "Recent Walk-In 1d")
}

func TestCashTenderedChangeCalculationOnWalkInAndMembership(t *testing.T) {
	srv := setupTestServer(t)

	loginBody, _ := json.Marshal(map[string]string{"username": "desk", "password": "desk123"})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewReader(loginBody))
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	var deskResp struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &deskResp)

	// 1. Insufficient cash must fail
	badCash, _ := json.Marshal(models.WalkInEntry{
		GuardianName: "Ramesh Kumar", GuardianPhone: "9844001122",
		KidsNames: []string{"Diya", "Rohan"}, KidsCount: 2, ZoneAccess: "kids_play",
		PaymentMethod: "cash", CashTenderedCents: 40000, WaiverSigned: true,
	})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/walkins", bytes.NewReader(badCash))
	req.Header.Set("Authorization", "Bearer "+deskResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("insufficient cash expected 400, got %d", rec.Code)
	}

	// 2. Walk-in 2 kids @ ₹249 = ₹498 (49800 paise); customer gives ₹1000 (100000) -> change ₹502 (50200)
	goodCash, _ := json.Marshal(models.WalkInEntry{
		GuardianName: "Ramesh Kumar", GuardianPhone: "9844001122",
		KidsNames: []string{"Diya", "Rohan"}, KidsCount: 2, ZoneAccess: "kids_play",
		PaymentMethod: "cash", CashTenderedCents: 100000, WaiverSigned: true,
	})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/walkins", bytes.NewReader(goodCash))
	req.Header.Set("Authorization", "Bearer "+deskResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("cash walkin expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	var wi models.WalkInEntry
	_ = json.Unmarshal(rec.Body.Bytes(), &wi)
	if wi.TotalCents != 49800 || wi.CashTenderedCents != 100000 || wi.CashChangeCents != 50200 {
		t.Fatalf("unexpected cash change calculation: %+v", wi)
	}

	// 3. Membership cash payment: ₹1,499 (149900 paise), customer gives ₹2,000 (200000) -> change ₹501 (50100)
	memCash, _ := json.Marshal(models.Membership{
		CustomerID: "cust_priya", PlanID: "plan_kids_month",
		PaymentMethod: "cash", CashTenderedCents: 200000,
	})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/memberships", bytes.NewReader(memCash))
	req.Header.Set("Authorization", "Bearer "+deskResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("cash membership expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	var mem models.Membership
	_ = json.Unmarshal(rec.Body.Bytes(), &mem)
	if mem.AmountPaidCents != 149900 || mem.CashTenderedCents != 200000 || mem.CashChangeCents != 50100 {
		t.Fatalf("unexpected membership cash change: %+v", mem)
	}
}

func TestCenterEmailAndCustomerRegistrationAndInvoiceEmails(t *testing.T) {
	srv := setupTestServer(t)

	type sentMsg struct {
		to, replyTo, subject, html, text string
	}
	var sent []sentMsg
	srv.SetHTMLMailSenderForTest(func(cfg exporter.SMTPConfig, to, replyTo, subject, htmlBody, textBody string) error {
		sent = append(sent, sentMsg{to: to, replyTo: replyTo, subject: subject, html: htmlBody, text: textBody})
		return nil
	})

	loginBody, _ := json.Marshal(map[string]string{"username": "admin", "password": "admin123"})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewReader(loginBody))
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	var adminResp struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &adminResp)

	// 1. Configure Center Profile Email + SMTP + Customer Email Enabled
	setBody, _ := json.Marshal(models.ArenaSettings{
		ArenaName:            "Sunrise Play & Pool",
		ArenaAddress:         "10 Park Avenue, Chennai",
		ArenaPhone:           "+91 44 4000 1234",
		ArenaEmail:           "hello@sunriseclub.in",
		CurrencyCode:         "INR",
		CurrencySymbol:       "₹",
		WalkInPoolPriceCents: 29900,
		WalkInKidsPriceCents: 24900,
		WalkInBothPriceCents: 44900,
		CustomerEmailEnabled: true,
		SMTPHost:             "smtp.sunriseclub.in",
		SMTPPort:             587,
	})
	req = httptest.NewRequest(http.MethodPut, "/api/v1/settings", bytes.NewReader(setBody))
	req.Header.Set("Authorization", "Bearer "+adminResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("settings update expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var savedSet models.ArenaSettings
	_ = json.Unmarshal(rec.Body.Bytes(), &savedSet)
	if savedSet.ArenaEmail != "hello@sunriseclub.in" || !savedSet.CustomerEmailEnabled {
		t.Fatalf("expected center email & customer email enabled saved, got %+v", savedSet)
	}

	// 2. Register member with email -> sends welcome email automatically with Center Email as Reply-To & header
	cBody, _ := json.Marshal(models.Customer{
		FullName: "Meena Sundaram", Phone: "9840011223", Email: "meena@example.com", WaiverSigned: true,
	})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/customers", bytes.NewReader(cBody))
	req.Header.Set("Authorization", "Bearer "+adminResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create customer expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	var cust models.Customer
	_ = json.Unmarshal(rec.Body.Bytes(), &cust)
	if cust.EmailStatus != "Sent to meena@example.com" || len(sent) != 1 {
		t.Fatalf("expected registration email sent, got status=%q sent=%d", cust.EmailStatus, len(sent))
	}
	if sent[0].replyTo != "hello@sunriseclub.in" || !strings.Contains(sent[0].html, "hello@sunriseclub.in") || !strings.Contains(sent[0].html, "Meena Sundaram") {
		t.Fatalf("unexpected registration email content: %+v", sent[0])
	}

	// 3. Issue Membership in Cash with change -> sends invoice email with Payment Mode + Cash/Change + Center Email
	mBody, _ := json.Marshal(models.Membership{
		CustomerID: cust.ID, PlanID: "plan_kids_month", PaymentMethod: "cash", CashTenderedCents: 200000,
	})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/memberships", bytes.NewReader(mBody))
	req.Header.Set("Authorization", "Bearer "+adminResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create membership expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	var mem models.Membership
	_ = json.Unmarshal(rec.Body.Bytes(), &mem)
	if mem.EmailStatus != "Sent to meena@example.com" || len(sent) != 2 {
		t.Fatalf("expected membership invoice email sent, got status=%q sent=%d", mem.EmailStatus, len(sent))
	}
	if !strings.Contains(sent[1].html, "Cash") || !strings.Contains(sent[1].html, "₹2000") || !strings.Contains(sent[1].html, "₹501") {
		t.Fatalf("expected payment mode & cash change on membership invoice email, got: %s", sent[1].html)
	}

	// 4. Create Walk-In with guardian_email -> sends walk-in invoice automatically + manual resend works
	wiBody, _ := json.Marshal(models.WalkInEntry{
		GuardianName: "Karthik Nair", GuardianPhone: "9840099887", GuardianEmail: "karthik@example.com",
		KidsNames: []string{"Ananya"}, KidsCount: 1, ZoneAccess: "kids_play",
		PaymentMethod: "upi", WaiverSigned: true,
	})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/walkins", bytes.NewReader(wiBody))
	req.Header.Set("Authorization", "Bearer "+adminResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create walkin expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	var wi models.WalkInEntry
	_ = json.Unmarshal(rec.Body.Bytes(), &wi)
	if wi.EmailStatus != "Sent to karthik@example.com" || len(sent) != 3 {
		t.Fatalf("expected walk-in invoice email sent, got status=%q sent=%d", wi.EmailStatus, len(sent))
	}
	if !strings.Contains(sent[2].html, "UPI / QR Pay") || !strings.Contains(sent[2].html, wi.BillNumber) {
		t.Fatalf("expected payment mode & bill number on walk-in invoice email, got: %s", sent[2].html)
	}

	// 5. On-demand invoice resend to alternate email
	req = httptest.NewRequest(http.MethodPost, "/api/v1/walkins/"+wi.ID+"/email", bytes.NewReader([]byte(`{"email":"alt@example.com"}`)))
	req.Header.Set("Authorization", "Bearer "+adminResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || len(sent) != 4 || sent[3].to != "alt@example.com" {
		t.Fatalf("on-demand walkin invoice email failed: code=%d sent=%d", rec.Code, len(sent))
	}

	// 6. POST /api/v1/settings/test-email sends test email (using saved settings + inline target)
	req = httptest.NewRequest(http.MethodPost, "/api/v1/settings/test-email", bytes.NewReader([]byte(`{"email":"verify@example.com"}`)))
	req.Header.Set("Authorization", "Bearer "+adminResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || len(sent) != 5 || sent[4].to != "verify@example.com" {
		t.Fatalf("settings test-email failed: code=%d sent=%d body=%s", rec.Code, len(sent), rec.Body.String())
	}

	// 7. Entering only @gmail.com username + password auto-fills smtp.gmail.com:587 and from address
	gmailOnly, _ := json.Marshal(models.ArenaSettings{
		ArenaName: "PlayArena", SMTPUsername: "playarenaplvd@gmail.com", SMTPPassword: "abcd efgh ijkl mnop",
	})
	req = httptest.NewRequest(http.MethodPut, "/api/v1/settings", bytes.NewReader(gmailOnly))
	req.Header.Set("Authorization", "Bearer "+adminResp.Token)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("update gmail-only settings failed: %d %s", rec.Code, rec.Body.String())
	}
	var updatedGmail models.ArenaSettings
	_ = json.Unmarshal(rec.Body.Bytes(), &updatedGmail)
	if updatedGmail.SMTPHost != "smtp.gmail.com" || updatedGmail.SMTPPort != 587 || updatedGmail.SMTPFrom != "playarenaplvd@gmail.com" {
		t.Fatalf("expected auto-configured Gmail SMTP settings, got host=%q port=%d from=%q", updatedGmail.SMTPHost, updatedGmail.SMTPPort, updatedGmail.SMTPFrom)
	}
}

func TestFoodMenuAndIntegratedWalkInOrdering(t *testing.T) {
	srv := setupTestServer(t)

	loginAs := func(u, p string) string {
		b, _ := json.Marshal(map[string]string{"username": u, "password": p})
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewReader(b)))
		if rec.Code != http.StatusOK {
			t.Fatalf("login %s failed: %d", u, rec.Code)
		}
		var out struct{ Token string `json:"token"` }
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return out.Token
	}
	adminTok := loginAs("admin", "admin123")
	deskTok := loginAs("desk", "desk123")

	// 1. Starter Popcorn, Snacks & Cool Drinks menu is pre-seeded
	req := httptest.NewRequest(http.MethodGet, "/api/v1/food/items", nil)
	req.Header.Set("Authorization", "Bearer "+deskTok)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/food/items expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var seeded []models.FoodItem
	_ = json.Unmarshal(rec.Body.Bytes(), &seeded)
	if len(seeded) < 6 {
		t.Fatalf("expected seeded popcorn/snacks/cool_drinks menu, got %d items", len(seeded))
	}

	// 2. Front Desk cannot create menu items (403); Admin creates custom item (201)
	newItemBody, _ := json.Marshal(models.FoodItem{
		Name: "Peri Peri Popcorn", Category: "popcorn", PriceCents: 12000, Description: "Spicy butter tub", Available: true,
	})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/food/items", bytes.NewReader(newItemBody))
	req.Header.Set("Authorization", "Bearer "+deskTok)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("front_desk POST /api/v1/food/items expected 403, got %d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodPost, "/api/v1/food/items", bytes.NewReader(newItemBody))
	req.Header.Set("Authorization", "Bearer "+adminTok)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("admin POST /api/v1/food/items expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	var customItem models.FoodItem
	_ = json.Unmarshal(rec.Body.Bytes(), &customItem)

	// 3. Walk-in entry with food items ordered simultaneously (1 kid Kids Play ₹249 + 2x Peri Peri Popcorn ₹240 + 1x Chilled Cola ₹50 = ₹539)
	wiBody, _ := json.Marshal(models.WalkInEntry{
		GuardianName: "Ramesh Iyer", GuardianPhone: "9811122233", KidsNames: []string{"Diya"}, KidsCount: 1,
		ZoneAccess: "kids_play", PaymentMethod: "cash", CashTenderedCents: 60000, WaiverSigned: true,
		FoodItems: []models.WalkInFoodItem{
			{FoodItemID: customItem.ID, Qty: 2},
			{FoodItemID: "food_cola", Qty: 1},
		},
	})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/walkins", bytes.NewReader(wiBody))
	req.Header.Set("Authorization", "Bearer "+deskTok)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("walkin with food order expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	var wi models.WalkInEntry
	_ = json.Unmarshal(rec.Body.Bytes(), &wi)
	if wi.EntryTotalCents != 24900 || wi.FoodTotalCents != 29000 || wi.TotalCents != 53900 || wi.CashChangeCents != 6100 || len(wi.FoodItems) != 2 {
		t.Fatalf("unexpected walkin+food totals: entry=%d food=%d total=%d change=%d items=%d",
			wi.EntryTotalCents, wi.FoodTotalCents, wi.TotalCents, wi.CashChangeCents, len(wi.FoodItems))
	}

	// 4. Standalone counter food order by front_desk records bill + financial ledger
	orderBody, _ := json.Marshal(models.FoodOrder{
		CustomerName: "Priya", PaymentMethod: "cash", CashTenderedCents: 20000,
		Items: []models.WalkInFoodItem{{FoodItemID: "food_fries", Qty: 1}, {FoodItemID: "food_cola", Qty: 1}},
	})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/food/orders", bytes.NewReader(orderBody))
	req.Header.Set("Authorization", "Bearer "+deskTok)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/v1/food/orders expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	var fo models.FoodOrder
	_ = json.Unmarshal(rec.Body.Bytes(), &fo)
	if fo.TotalCents != 14900 || fo.CashChangeCents != 5100 {
		t.Fatalf("unexpected standalone food order totals: total=%d change=%d", fo.TotalCents, fo.CashChangeCents)
	}

	// 5. Financial Audit includes standalone food_order in FoodBills / FoodCents
	req = httptest.NewRequest(http.MethodGet, "/api/v1/finance/report?period=daily", nil)
	req.Header.Set("Authorization", "Bearer "+adminTok)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("finance report failed: %d", rec.Code)
	}
	var fin models.FinanceReport
	_ = json.Unmarshal(rec.Body.Bytes(), &fin)
	if len(fin.Buckets) == 0 || fin.Buckets[0].FoodBills != 1 || fin.Buckets[0].FoodCents != 14900 {
		t.Fatalf("expected finance food bucket (1 bill / 14900), got %+v", fin.Buckets)
	}
}

func TestBirthdayPartyBookingAvailabilityPricingAndWalkInBlock(t *testing.T) {
	srv := setupTestServer(t)

	loginAs := func(u, p string) string {
		b, _ := json.Marshal(map[string]string{"username": u, "password": p})
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewReader(b)))
		if rec.Code != http.StatusOK {
			t.Fatalf("login %s failed: %d", u, rec.Code)
		}
		var out struct{ Token string `json:"token"` }
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return out.Token
	}
	adminTok := loginAs("admin", "admin123")
	deskTok := loginAs("desk", "desk123")

	// 1. Admin configures facility party rate + custom facility combination package pricing
	zUpd, _ := json.Marshal(models.Zone{
		Name: "Kids Play Area", MaxCapacity: 60, WalkInPriceCents: 24900, PartyPriceCents: 600000, Status: "open",
	})
	req := httptest.NewRequest(http.MethodPut, "/api/v1/zones/kids_play", bytes.NewReader(zUpd))
	req.Header.Set("Authorization", "Bearer "+adminTok)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("update kids_play party price failed: %d %s", rec.Code, rec.Body.String())
	}

	setBody, _ := json.Marshal(models.ArenaSettings{
		ArenaName:           "PlayArena",
		PartyBothPriceCents: 999900,
		PartyPackages: []models.PartyPackageRule{
			{Name: "VIP Pool + Kids Combo", ZoneIDs: []string{"kids_play", "swimming_pool"}, PriceCents: 950000},
		},
	})
	req = httptest.NewRequest(http.MethodPut, "/api/v1/settings", bytes.NewReader(setBody))
	req.Header.Set("Authorization", "Bearer "+adminTok)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("update settings party pricing failed: %d %s", rec.Code, rec.Body.String())
	}

	// 2. Date >= 1 month away must NOT be allowed; date < 1 month must be allowed with configured combo price
	today := time.Now().In(time.Local)
	todayStr := today.Format("2006-01-02")
	oneMonthOutStr := today.AddDate(0, 1, 0).Format("2006-01-02")
	pastStr := today.AddDate(0, 0, -1).Format("2006-01-02")

	req = httptest.NewRequest(http.MethodGet, "/api/v1/parties/availability?date="+oneMonthOutStr+"&start_time=14:00&end_time=17:00&zone_access=swimming_pool,kids_play", nil)
	req.Header.Set("Authorization", "Bearer "+deskTok)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("availability check expected 200, got %d", rec.Code)
	}
	var farAvail models.PartyAvailabilityResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &farAvail)
	if farAvail.Available || !strings.Contains(farAvail.Reason, "less than 1 month") {
		t.Fatalf("expected date >= 1 month rejected cleanly, got %+v", farAvail)
	}

	// Also ensure past date fails booking
	badPast, _ := json.Marshal(models.PartyBooking{
		HostName: "Late", HostPhone: "9000000000", PartyDate: pastStr, StartTime: "14:00", EndTime: "17:00", ZoneAccess: "kids_play",
	})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/parties", bytes.NewReader(badPast))
	req.Header.Set("Authorization", "Bearer "+deskTok)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("past party date expected 400, got %d", rec.Code)
	}

	// Check availability for today with combo facilities
	req = httptest.NewRequest(http.MethodGet, "/api/v1/parties/availability?date="+todayStr+"&start_time=14:00&end_time=17:00&zone_access=swimming_pool,kids_play", nil)
	req.Header.Set("Authorization", "Bearer "+deskTok)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	var todayAvail models.PartyAvailabilityResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &todayAvail)
	if !todayAvail.Available || todayAvail.BasePriceCents != 950000 {
		t.Fatalf("expected combo available at 950000, got %+v", todayAvail)
	}

	// 3. Confirm booking today (with cash change + food item) -> blocks overlapping party slot AND blocks Walk-Ins on today!
	ptyReq, _ := json.Marshal(models.PartyBooking{
		HostName: "Anjali Menon", HostPhone: "9876500111", BirthdayKidName: "Aarav", BirthdayKidAge: 7,
		PartyDate: todayStr, StartTime: "14:00", EndTime: "17:00", ZoneAccess: "swimming_pool,kids_play",
		GuestsCount: 25, PaymentMethod: "cash", CashTenderedCents: 1000000,
		FoodItems: []models.WalkInFoodItem{{FoodItemID: "food_popcorn_salted", Qty: 2}},
	})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/parties", bytes.NewReader(ptyReq))
	req.Header.Set("Authorization", "Bearer "+deskTok)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create birthday booking expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	var created models.PartyBooking
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	// Base 950000 + 2*8000 (16000) = 966000; cash 1000000 -> change 34000
	if created.BasePriceCents != 950000 || created.FoodTotalCents != 16000 || created.TotalCents != 966000 || created.CashChangeCents != 34000 {
		t.Fatalf("unexpected party billing: %+v", created)
	}

	// Availability check during overlapping 15:00-18:00 returns Available=false + WalkInBlockedToday=true
	req = httptest.NewRequest(http.MethodGet, "/api/v1/parties/availability?date="+todayStr+"&start_time=15:00&end_time=18:00&zone_access=kids_play", nil)
	req.Header.Set("Authorization", "Bearer "+deskTok)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	var overlapAvail models.PartyAvailabilityResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &overlapAvail)
	if overlapAvail.Available || !overlapAvail.WalkInBlockedToday {
		t.Fatalf("expected slot conflict and walkin_blocked_today=true, got %+v", overlapAvail)
	}

	// Attempt Walk-In today -> MUST be blocked (400)!
	wiReq, _ := json.Marshal(models.WalkInEntry{
		GuardianName: "Blocked Guest", GuardianPhone: "9811199999", KidsNames: []string{"Neil"}, KidsCount: 1,
		ZoneAccess: "kids_play", PaymentMethod: "upi", WaiverSigned: true,
	})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/walkins", bytes.NewReader(wiReq))
	req.Header.Set("Authorization", "Bearer "+deskTok)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "walk-ins are not allowed today") {
		t.Fatalf("expected walk-in blocked today due to birthday booking, got code=%d body=%s", rec.Code, rec.Body.String())
	}

	// Financial Audit includes party booking revenue
	req = httptest.NewRequest(http.MethodGet, "/api/v1/finance/report?period=daily", nil)
	req.Header.Set("Authorization", "Bearer "+adminTok)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	var fin models.FinanceReport
	_ = json.Unmarshal(rec.Body.Bytes(), &fin)
	if len(fin.Buckets) == 0 || fin.Buckets[0].PartyBills != 1 || fin.Buckets[0].PartyCents != 966000 {
		t.Fatalf("expected finance party bucket (1 bill / 966000), got %+v", fin.Buckets)
	}

	// 4. Cancelling the party booking re-allows Walk-Ins today
	req = httptest.NewRequest(http.MethodPatch, "/api/v1/parties/"+created.ID+"/status", bytes.NewReader([]byte(`{"status":"cancelled"}`)))
	req.Header.Set("Authorization", "Bearer "+deskTok)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("cancel booking expected 200, got %d", rec.Code)
	}
	req = httptest.NewRequest(http.MethodPost, "/api/v1/walkins", bytes.NewReader(wiReq))
	req.Header.Set("Authorization", "Bearer "+deskTok)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("walk-in after booking cancellation expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
}
