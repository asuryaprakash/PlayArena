package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io/fs"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/skip2/go-qrcode"

	"playarena/internal/auth"
	"playarena/internal/exporter"
	"playarena/internal/models"
	"playarena/internal/store"
)

type ctxKey string

const claimsKey ctxKey = "claims"

// Server exposes REST APIs and embedded Desktop/Web/Mobile UIs.
type Server struct {
	store          store.Store
	jwtSecret      string
	webFS          fs.FS
	dbDriver       string
	mux            *http.ServeMux
	mailSender     func(cfg exporter.SMTPConfig, to, subject, body, attachName string, zipData []byte) error
	htmlMailSender func(cfg exporter.SMTPConfig, to, replyTo, subject, htmlBody, textBody string) error
}

// NewServer constructs the HTTP router with CORS and API routes.
func NewServer(st store.Store, jwtSecret, dbDriver string, webFS fs.FS) *Server {
	s := &Server{
		store:          st,
		jwtSecret:      jwtSecret,
		webFS:          webFS,
		dbDriver:       dbDriver,
		mux:            http.NewServeMux(),
		mailSender:     exporter.SendEmailWithZip,
		htmlMailSender: exporter.SendEmailHTML,
	}
	s.routes()
	return s
}

// SetMailSenderForTest overrides zipped attachment SMTP delivery for automated tests.
func (s *Server) SetMailSenderForTest(fn func(cfg exporter.SMTPConfig, to, subject, body, attachName string, zipData []byte) error) {
	s.mailSender = fn
}

// SetHTMLMailSenderForTest overrides HTML registration/invoice email delivery for automated tests.
func (s *Server) SetHTMLMailSenderForTest(fn func(cfg exporter.SMTPConfig, to, replyTo, subject, htmlBody, textBody string) error) {
	s.htmlMailSender = fn
}

// StartMaintenanceWorkers starts periodic 1-month audit log archiving and scheduled zipped Excel audit emails.
func (s *Server) StartMaintenanceWorkers(ctx context.Context) {
	go func() {
		s.RunAuditMaintenanceTick(ctx)
		ticker := time.NewTicker(1 * time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.RunAuditMaintenanceTick(ctx)
			}
		}
	}()
}

// RunAuditMaintenanceTick archives logs older than 1 month and dispatches scheduled zipped Excel audit emails if due.
func (s *Server) RunAuditMaintenanceTick(ctx context.Context) {
	cutoff := time.Now().UTC().AddDate(0, -1, 0).Format(time.RFC3339)
	if moved, err := s.store.ArchiveOldAuditLogs(ctx, cutoff); err != nil {
		log.Printf("audit archive tick failed: %v", err)
	} else if moved > 0 {
		log.Printf("archived %d audit log(s) older than 1 month", moved)
	}

	st, err := s.store.GetSettings(ctx)
	if err != nil || !st.AuditEmailEnabled || strings.TrimSpace(st.AuditEmailTo) == "" {
		return
	}
	if !isAuditEmailDue(st.LastAuditEmailSentAt, st.AuditEmailFrequency) {
		return
	}
	if _, err := s.SendAuditReportEmail(ctx, false); err != nil {
		log.Printf("periodic audit email failed: %v", err)
	}
}

func isAuditEmailDue(lastSentISO, freq string) bool {
	if strings.TrimSpace(lastSentISO) == "" {
		return true
	}
	last, err := time.Parse(time.RFC3339, lastSentISO)
	if err != nil {
		return true
	}
	var interval time.Duration
	switch strings.ToLower(strings.TrimSpace(freq)) {
	case "daily":
		interval = 24 * time.Hour
	case "monthly":
		interval = 30 * 24 * time.Hour
	default:
		interval = 7 * 24 * time.Hour
	}
	return time.Since(last) >= interval
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// CORS headers allow Desktop, LAN Mobile browsers, and future React Native / Flutter apps.
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
	w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	s.mux.ServeHTTP(w, r)
}

func (s *Server) routes() {
	// Public health, auth, QR image rendering, settings read, and Member Mobile lookup
	s.mux.HandleFunc("/api/v1/health", s.handleHealth)
	s.mux.HandleFunc("/api/v1/auth/login", s.handleLogin)
	s.mux.HandleFunc("/api/v1/passes/qr.png", s.handleQRImage)
	s.mux.HandleFunc("/api/v1/mobile/pass", s.handleMobilePass)
	s.mux.HandleFunc("/api/v1/settings", s.handleSettings)

	// Authenticated staff endpoints (role-restricted)
	rolesFrontDesk := []string{"admin", "front_desk"}
	rolesGate := []string{"admin", "front_desk", "lifeguard", "play_attendant"}
	rolesMaintenance := []string{"admin", "maintenance"}
	rolesAdmin := []string{"admin"}

	s.mux.HandleFunc("/api/v1/auth/me", s.requireAuth(s.handleMe))
	s.mux.HandleFunc("/api/v1/settings/test-email", s.requireRole(rolesAdmin, s.handleTestEmail))
	s.mux.HandleFunc("/api/v1/dashboard", s.requireAuth(s.handleDashboard))
	s.mux.HandleFunc("/api/v1/zones", s.requireAuth(s.handleZones))
	s.mux.HandleFunc("/api/v1/zones/", s.requireAuth(s.handleZoneByID))
	s.mux.HandleFunc("/api/v1/customers", s.requireRole(rolesFrontDesk, s.handleCustomers))
	s.mux.HandleFunc("/api/v1/customers/", s.requireRole(rolesFrontDesk, s.handleCustomerByID))
	s.mux.HandleFunc("/api/v1/plans", s.requireRole(rolesFrontDesk, s.handlePlans))
	s.mux.HandleFunc("/api/v1/plans/", s.requireRole(rolesAdmin, s.handlePlanByID))
	s.mux.HandleFunc("/api/v1/memberships", s.requireRole(rolesFrontDesk, s.handleMemberships))
	s.mux.HandleFunc("/api/v1/memberships/", s.requireRole(rolesFrontDesk, s.handleMembershipByID))
	s.mux.HandleFunc("/api/v1/access/scan", s.requireRole(rolesGate, s.handleAccessScan))
	s.mux.HandleFunc("/api/v1/access/checkout", s.requireRole(rolesGate, s.handleForceCheckout))
	s.mux.HandleFunc("/api/v1/access/occupants", s.requireRole(rolesGate, s.handleActiveOccupants))
	s.mux.HandleFunc("/api/v1/access/logs", s.requireRole(rolesGate, s.handleAccessLogs))
	s.mux.HandleFunc("/api/v1/maintenance/tasks", s.requireRole(rolesMaintenance, s.handleMaintTasks))
	s.mux.HandleFunc("/api/v1/maintenance/tasks/", s.requireRole(rolesMaintenance, s.handleMaintTaskByID))
	s.mux.HandleFunc("/api/v1/maintenance/logs", s.requireRole(rolesMaintenance, s.handleMaintLogs))
	s.mux.HandleFunc("/api/v1/employees", s.requireRole(rolesMaintenance, s.handleEmployees))
	s.mux.HandleFunc("/api/v1/employees/", s.requireRole(rolesAdmin, s.handleEmployeeByID))
	s.mux.HandleFunc("/api/v1/walkins", s.requireRole(rolesFrontDesk, s.handleWalkIns))
	s.mux.HandleFunc("/api/v1/walkins/", s.requireRole(rolesFrontDesk, s.handleWalkInByID))
	s.mux.HandleFunc("/api/v1/food/items", s.requireRole(rolesFrontDesk, s.handleFoodItems))
	s.mux.HandleFunc("/api/v1/food/items/", s.requireRole(rolesAdmin, s.handleFoodItemByID))
	s.mux.HandleFunc("/api/v1/food/orders", s.requireRole(rolesFrontDesk, s.handleFoodOrders))
	s.mux.HandleFunc("/api/v1/parties/availability", s.requireRole(rolesFrontDesk, s.handlePartyAvailability))
	s.mux.HandleFunc("/api/v1/parties", s.requireRole(rolesFrontDesk, s.handlePartyBookings))
	s.mux.HandleFunc("/api/v1/parties/", s.requireRole(rolesFrontDesk, s.handlePartyBookingByID))
	s.mux.HandleFunc("/api/v1/finance/report", s.requireRole(rolesAdmin, s.handleFinanceReport))
	s.mux.HandleFunc("/api/v1/expenses", s.requireRole(rolesAdmin, s.handleExpenses))
	s.mux.HandleFunc("/api/v1/expenses/", s.requireRole(rolesAdmin, s.handleExpenseByID))
	s.mux.HandleFunc("/api/v1/audit", s.requireRole(rolesAdmin, s.handleAuditLogs))
	s.mux.HandleFunc("/api/v1/audit/stats", s.requireRole(rolesAdmin, s.handleAuditStats))
	s.mux.HandleFunc("/api/v1/audit/archive", s.requireRole(rolesAdmin, s.handleAuditArchive))
	s.mux.HandleFunc("/api/v1/audit/export-zip", s.requireRole(rolesAdmin, s.handleAuditExportZip))
	s.mux.HandleFunc("/api/v1/audit/cleanup", s.requireRole(rolesAdmin, s.handleAuditCleanup))
	s.mux.HandleFunc("/api/v1/audit/email-now", s.requireRole(rolesAdmin, s.handleAuditEmailNow))

	// Static & SPA routes
	fileServer := http.FileServer(http.FS(s.webFS))
	s.mux.HandleFunc("/mobile", s.serveStaticFile("mobile.html"))
	s.mux.HandleFunc("/scanner", s.serveStaticFile("scanner.html"))
	s.mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" || r.URL.Path == "/index.html" {
			s.serveStaticFile("index.html")(w, r)
			return
		}
		fileServer.ServeHTTP(w, r)
	})
}

func (s *Server) serveStaticFile(name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		data, err := fs.ReadFile(s.webFS, name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		if strings.HasSuffix(name, ".html") {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
		}
		_, _ = w.Write(data)
	}
}

func (s *Server) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		hdr := r.Header.Get("Authorization")
		if !strings.HasPrefix(hdr, "Bearer ") {
			writeError(w, http.StatusUnauthorized, "missing bearer token")
			return
		}
		claims, err := auth.ParseToken(s.jwtSecret, strings.TrimPrefix(hdr, "Bearer "))
		if err != nil {
			writeError(w, http.StatusUnauthorized, err.Error())
			return
		}
		ctx := context.WithValue(r.Context(), claimsKey, claims)
		next(w, r.WithContext(ctx))
	}
}

func (s *Server) requireRole(allowed []string, next http.HandlerFunc) http.HandlerFunc {
	return s.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		claims := getClaims(r)
		for _, role := range allowed {
			if claims != nil && claims.Role == role {
				next(w, r)
				return
			}
		}
		writeError(w, http.StatusForbidden, "role not authorized for this resource")
	})
}

func allowedTabsForRole(role string) ([]string, string) {
	switch role {
	case "admin":
		return []string{"dashboard", "scanner", "walkin", "parties", "food", "customers", "memberships", "maintenance", "finance", "audit", "admin"}, "dashboard"
	case "front_desk":
		return []string{"dashboard", "scanner", "walkin", "parties", "food", "customers", "memberships"}, "dashboard"
	case "maintenance":
		return []string{"dashboard", "maintenance"}, "maintenance"
	case "lifeguard", "play_attendant":
		return []string{"dashboard", "scanner"}, "scanner"
	default:
		return []string{"dashboard"}, "dashboard"
	}
}

func getClaims(r *http.Request) *auth.Claims {
	v, _ := r.Context().Value(claimsKey).(*auth.Claims)
	return v
}

func writeJSON(w http.ResponseWriter, status int, payload interface{}) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func decodeJSON(r *http.Request, dst interface{}) error {
	defer r.Body.Close()
	return json.NewDecoder(r.Body).Decode(dst)
}

func clientIP(r *http.Request) string {
	if fwd := r.Header.Get("X-Forwarded-For"); fwd != "" {
		return strings.TrimSpace(strings.Split(fwd, ",")[0])
	}
	return r.RemoteAddr
}

func (s *Server) audit(r *http.Request, action, entityType, entityID, summary string, details map[string]interface{}) {
	claims := getClaims(r)
	actorID, actorUser, actorRole := "", "system", ""
	if claims != nil {
		actorID = claims.EmployeeID
		actorUser = claims.Username
		actorRole = claims.Role
	}
	detailsStr := "{}"
	if details != nil {
		if b, err := json.Marshal(details); err == nil {
			detailsStr = string(b)
		}
	}
	_ = s.store.RecordAudit(r.Context(), models.AuditLog{
		ActorID:       actorID,
		ActorUsername: actorUser,
		ActorRole:     actorRole,
		Action:        action,
		EntityType:    entityType,
		EntityID:      entityID,
		Summary:       summary,
		DetailsJSON:   detailsStr,
		IPAddress:     clientIP(r),
	})
}

func (s *Server) handleAuditLogs(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	logs, err := s.store.QueryAuditLogs(r.Context(), models.AuditQuery{
		Query:      q.Get("q"),
		EntityType: q.Get("entity_type"),
		Action:     q.Get("action"),
		Actor:      q.Get("actor"),
		FromDate:   q.Get("from"),
		ToDate:     q.Get("to"),
		Scope:      q.Get("scope"),
		Limit:      limit,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, logs)
}

func (s *Server) handleAuditStats(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	stats, err := s.store.GetAuditStats(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, stats)
}

func (s *Server) handleAuditArchive(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	cutoff := time.Now().UTC().AddDate(0, -1, 0).Format(time.RFC3339)
	moved, err := s.store.ArchiveOldAuditLogs(r.Context(), cutoff)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	stats, _ := s.store.GetAuditStats(r.Context())
	s.audit(r, "archive", "audit", "retention_1m", fmt.Sprintf("Archived %d audit logs older than 1 month", moved), map[string]interface{}{
		"archived_count": moved, "cutoff": cutoff,
	})
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"archived_count": moved,
		"stats":          stats,
	})
}

func (s *Server) handleAuditExportZip(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	scope := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("scope")))
	if scope == "" {
		scope = "archived"
	}
	// Ensure logs older than 1 month are archived before exporting archive scope
	if scope == "archived" {
		cutoff := time.Now().UTC().AddDate(0, -1, 0).Format(time.RFC3339)
		_, _ = s.store.ArchiveOldAuditLogs(r.Context(), cutoff)
	}
	logs, err := s.store.QueryAuditLogs(r.Context(), models.AuditQuery{
		Scope: scope,
		Limit: 500,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if scope == "archived" && len(logs) == 0 {
		writeError(w, http.StatusBadRequest, "no archived audit logs older than 1 month to export")
		return
	}
	settings, _ := s.store.GetSettings(r.Context())
	arenaName := "PlayArena"
	if settings != nil && settings.ArenaName != "" {
		arenaName = settings.ArenaName
	}
	zipBytes, zipName, _, err := exporter.BuildZippedAuditExcel(logs, arenaName, scope+"_"+time.Now().Format("20060102_150405"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if scope == "archived" || scope == "all" {
		_, _ = s.store.MarkArchivedAuditExported(r.Context())
	}
	s.audit(r, "export", "audit", scope, fmt.Sprintf("Exported %d %s audit logs to %s", len(logs), scope, zipName), map[string]interface{}{
		"scope": scope, "rows": len(logs), "filename": zipName,
	})
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", zipName))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(zipBytes)
}

func (s *Server) handleAuditCleanup(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	deleted, err := s.store.CleanupExportedAuditLogs(r.Context())
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	stats, _ := s.store.GetAuditStats(r.Context())
	s.audit(r, "cleanup", "audit", "archive_cleanup", fmt.Sprintf("Cleaned up %d exported archived audit logs", deleted), map[string]interface{}{
		"deleted_count": deleted,
	})
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"deleted_count": deleted,
		"stats":         stats,
	})
}

// SendAuditReportEmail builds the zipped Excel workbook and emails it using configured SMTP + mailSender.
func (s *Server) SendAuditReportEmail(ctx context.Context, manual bool) (int, error) {
	st, err := s.store.GetSettings(ctx)
	if err != nil {
		return 0, err
	}
	if strings.TrimSpace(st.AuditEmailTo) == "" {
		return 0, errors.New("recipient email address is not configured")
	}
	logs, err := s.store.QueryAuditLogs(ctx, models.AuditQuery{
		Scope: "all",
		Limit: 500,
	})
	if err != nil {
		return 0, err
	}
	zipBytes, zipName, xlsxName, err := exporter.BuildZippedAuditExcel(logs, st.ArenaName, "report_"+time.Now().Format("20060102_150405"))
	if err != nil {
		return 0, err
	}
	freq := st.AuditEmailFrequency
	if freq == "" {
		freq = "weekly"
	}
	trigger := "Periodic (" + freq + ")"
	if manual {
		trigger = "Manual"
	}
	subject := fmt.Sprintf("[%s] %s Audit Report (%s)", st.ArenaName, trigger, time.Now().Format("2006-01-02"))
	body := fmt.Sprintf("%s — %s Audit Log Report\n\nTotal records included: %d\nAttached zipped Excel file: %s (contains %s)\nGenerated at: %s\n",
		st.ArenaName, trigger, len(logs), zipName, xlsxName, time.Now().Format(time.RFC3339))

	cfg := exporter.SMTPConfig{
		Host:     st.SMTPHost,
		Port:     st.SMTPPort,
		Username: st.SMTPUsername,
		Password: st.SMTPPassword,
		From:     st.SMTPFrom,
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if err := s.mailSender(cfg, st.AuditEmailTo, subject, body, zipName, zipBytes); err != nil {
		_ = s.store.RecordAuditEmailStatus(ctx, now, "Failed: "+err.Error())
		return len(logs), err
	}
	_ = s.store.RecordAuditEmailStatus(ctx, now, fmt.Sprintf("Sent %d rows (%s) to %s", len(logs), zipName, st.AuditEmailTo))
	return len(logs), nil
}

func (s *Server) handleAuditEmailNow(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	count, err := s.SendAuditReportEmail(r.Context(), true)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	st, _ := s.store.GetSettings(r.Context())
	recipient := ""
	sentAt := ""
	status := "sent"
	if st != nil {
		recipient = st.AuditEmailTo
		sentAt = st.LastAuditEmailSentAt
		status = st.LastAuditEmailStatus
	}
	s.audit(r, "email_export", "audit", "email_report", fmt.Sprintf("Emailed zipped Excel audit report (%d rows) to %s", count, recipient), map[string]interface{}{
		"rows": count, "recipient": recipient,
	})
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"rows_count": count,
		"recipient":  recipient,
		"sent_at":    sentAt,
		"status":     status,
	})
}

// --- Handlers ---

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"status":    "ok",
		"service":   "PlayArena",
		"db_driver": s.dbDriver,
		"cloud_ready": true,
	})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	emp, err := s.store.GetEmployeeByUsername(r.Context(), req.Username)
	if err != nil || !emp.Active || !auth.VerifyPassword(req.Password, emp.PasswordHash) {
		writeError(w, http.StatusUnauthorized, "invalid username or password")
		return
	}
	token, err := auth.SignToken(s.jwtSecret, auth.Claims{
		EmployeeID: emp.ID,
		Username:   emp.Username,
		FullName:   emp.FullName,
		Role:       emp.Role,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not issue token")
		return
	}
	_ = s.store.RecordAudit(r.Context(), models.AuditLog{
		ActorID: emp.ID, ActorUsername: emp.Username, ActorRole: emp.Role,
		Action: "login", EntityType: "auth", EntityID: emp.ID,
		Summary:   "Staff signed in: " + emp.FullName + " (" + emp.Role + ")",
		IPAddress: clientIP(r),
	})
	tabs, defTab := allowedTabsForRole(emp.Role)
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"token":        token,
		"employee":     emp,
		"allowed_tabs": tabs,
		"default_tab":  defTab,
	})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	claims := getClaims(r)
	emp, err := s.store.GetEmployeeByID(r.Context(), claims.EmployeeID)
	if err != nil {
		writeError(w, http.StatusNotFound, "employee not found")
		return
	}
	tabs, defTab := allowedTabsForRole(emp.Role)
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"employee":     emp,
		"allowed_tabs": tabs,
		"default_tab":  defTab,
	})
}

func (s *Server) handleDashboard(w http.ResponseWriter, r *http.Request) {
	summary, err := s.store.GetDashboardSummary(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, summary)
}

func (s *Server) handleZones(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		zones, err := s.store.ListZones(r.Context())
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, zones)
	case http.MethodPost:
		if getClaims(r).Role != "admin" {
			writeError(w, http.StatusForbidden, "admin role required")
			return
		}
		var z models.Zone
		if err := decodeJSON(r, &z); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		created, err := s.store.CreateZone(r.Context(), z)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		s.audit(r, "create", "zone", created.ID, "Added facility: "+created.Name+" (cap "+strconv.Itoa(created.MaxCapacity)+")", map[string]interface{}{
			"max_capacity": created.MaxCapacity, "walkin_price_cents": created.WalkInPriceCents, "status": created.Status,
		})
		writeJSON(w, http.StatusCreated, created)
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) handleZoneByID(w http.ResponseWriter, r *http.Request) {
	claims := getClaims(r)
	zoneID := strings.TrimPrefix(r.URL.Path, "/api/v1/zones/")
	if zoneID == "" {
		writeError(w, http.StatusBadRequest, "missing zone id")
		return
	}
	if r.Method == http.MethodDelete {
		if claims.Role != "admin" {
			writeError(w, http.StatusForbidden, "admin role required")
			return
		}
		if err := s.store.DeleteZone(r.Context(), zoneID); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				writeError(w, http.StatusNotFound, "facility not found")
				return
			}
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		s.audit(r, "delete", "zone", zoneID, "Deleted facility "+zoneID, nil)
		writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
		return
	}
	if r.Method != http.MethodPut && r.Method != http.MethodPatch {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if claims.Role != "admin" && claims.Role != "maintenance" {
		writeError(w, http.StatusForbidden, "admin or maintenance role required")
		return
	}
	var req models.Zone
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid body")
		return
	}
	req.ID = zoneID
	z, err := s.store.UpdateZone(r.Context(), req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.audit(r, "update", "zone", z.ID, "Updated facility "+z.Name+" ("+z.Status+", cap "+strconv.Itoa(z.MaxCapacity)+")", map[string]interface{}{
		"max_capacity": z.MaxCapacity, "walkin_price_cents": z.WalkInPriceCents, "status": z.Status,
	})
	writeJSON(w, http.StatusOK, z)
}

func (s *Server) handleCustomers(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		list, err := s.store.ListCustomers(r.Context(), r.URL.Query().Get("q"))
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, list)
	case http.MethodPost:
		var c models.Customer
		if err := decodeJSON(r, &c); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		if strings.TrimSpace(c.FullName) == "" || strings.TrimSpace(c.Phone) == "" {
			writeError(w, http.StatusBadRequest, "full_name and phone are required")
			return
		}
		created, err := s.store.CreateCustomer(r.Context(), c)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if strings.TrimSpace(created.Email) != "" {
			created.EmailStatus = s.trySendRegistrationEmail(r.Context(), created, false)
		}
		s.audit(r, "create", "customer", created.ID, "Registered member: "+created.FullName+" ("+created.Phone+")", map[string]interface{}{
			"phone": created.Phone, "email": created.Email, "is_minor": created.IsMinor, "waiver_signed": created.WaiverSigned,
			"has_photo": created.PhotoData != "", "has_aadhaar": created.AadhaarCopyData != "" || created.AadhaarNumber != "",
		})
		writeJSON(w, http.StatusCreated, created)
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) handleCustomerByID(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api/v1/customers/")
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		writeError(w, http.StatusBadRequest, "missing customer id")
		return
	}
	id := parts[0]
	if len(parts) == 2 && parts[1] == "email" && r.Method == http.MethodPost {
		var req struct {
			Email string `json:"email"`
		}
		_ = decodeJSON(r, &req)
		c, err := s.store.GetCustomer(r.Context(), id)
		if err != nil {
			writeError(w, http.StatusNotFound, "customer not found")
			return
		}
		if strings.TrimSpace(req.Email) != "" {
			c.Email = strings.TrimSpace(req.Email)
		}
		if strings.TrimSpace(c.Email) == "" {
			writeError(w, http.StatusBadRequest, "member email address is required")
			return
		}
		status := s.trySendRegistrationEmail(r.Context(), c, true)
		if strings.HasPrefix(status, "Failed:") {
			writeError(w, http.StatusBadRequest, status)
			return
		}
		s.audit(r, "email", "customer", c.ID, "Sent welcome registration email to "+c.Email, nil)
		writeJSON(w, http.StatusOK, map[string]string{"status": status, "email": c.Email})
		return
	}
	switch r.Method {
	case http.MethodGet:
		c, err := s.store.GetCustomer(r.Context(), id)
		if err != nil {
			writeError(w, http.StatusNotFound, "customer not found")
			return
		}
		writeJSON(w, http.StatusOK, c)
	case http.MethodPut:
		var c models.Customer
		if err := decodeJSON(r, &c); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		c.ID = id
		updated, err := s.store.UpdateCustomer(r.Context(), c)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		s.audit(r, "update", "customer", updated.ID, "Updated member: "+updated.FullName+" ("+updated.Phone+")", map[string]interface{}{
			"phone": updated.Phone, "waiver_signed": updated.WaiverSigned,
			"has_photo": updated.PhotoData != "", "has_aadhaar": updated.AadhaarCopyData != "" || updated.AadhaarNumber != "",
		})
		writeJSON(w, http.StatusOK, updated)
	case http.MethodDelete:
		if err := s.store.DeleteCustomer(r.Context(), id); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				writeError(w, http.StatusNotFound, "customer not found")
				return
			}
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		s.audit(r, "delete", "customer", id, "Deleted member "+id, nil)
		writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		st, err := s.store.GetSettings(r.Context())
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		st.SMTPPassword = ""
		writeJSON(w, http.StatusOK, st)
	case http.MethodPut:
		s.requireAuth(func(w http.ResponseWriter, r *http.Request) {
			if getClaims(r).Role != "admin" {
				writeError(w, http.StatusForbidden, "admin role required")
				return
			}
			var req models.ArenaSettings
			if err := decodeJSON(r, &req); err != nil {
				writeError(w, http.StatusBadRequest, "invalid JSON")
				return
			}
			updated, err := s.store.UpdateSettings(r.Context(), req)
			if err != nil {
				writeError(w, http.StatusBadRequest, err.Error())
				return
			}
			updated.SMTPPassword = ""
			s.audit(r, "update", "settings", "arena", "Updated arena/currency settings: "+updated.ArenaName+" ("+updated.CurrencyCode+" "+updated.CurrencySymbol+")", map[string]interface{}{
				"arena_name": updated.ArenaName, "currency_code": updated.CurrencyCode, "currency_symbol": updated.CurrencySymbol,
				"audit_email_enabled": updated.AuditEmailEnabled, "audit_email_frequency": updated.AuditEmailFrequency,
			})
			writeJSON(w, http.StatusOK, updated)
		})(w, r)
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func smtpConfigFromSettings(st *models.ArenaSettings) exporter.SMTPConfig {
	if st == nil {
		return exporter.SMTPConfig{}
	}
	from := strings.TrimSpace(st.SMTPFrom)
	if from == "" {
		from = strings.TrimSpace(st.ArenaEmail)
	}
	return exporter.SMTPConfig{
		Host:     st.SMTPHost,
		Port:     st.SMTPPort,
		Username: st.SMTPUsername,
		Password: st.SMTPPassword,
		From:     from,
	}
}

func (s *Server) handleTestEmail(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req struct {
		Email        string `json:"email"`
		SMTPHost     string `json:"smtp_host"`
		SMTPPort     int    `json:"smtp_port"`
		SMTPFrom     string `json:"smtp_from"`
		SMTPUsername string `json:"smtp_username"`
		SMTPPassword string `json:"smtp_password"`
	}
	_ = decodeJSON(r, &req)

	st, err := s.store.GetSettings(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if strings.TrimSpace(req.SMTPHost) != "" {
		st.SMTPHost = strings.TrimSpace(req.SMTPHost)
	}
	if req.SMTPPort > 0 {
		st.SMTPPort = req.SMTPPort
	}
	if strings.TrimSpace(req.SMTPFrom) != "" {
		st.SMTPFrom = strings.TrimSpace(req.SMTPFrom)
	}
	if strings.TrimSpace(req.SMTPUsername) != "" {
		st.SMTPUsername = strings.TrimSpace(req.SMTPUsername)
	}
	if req.SMTPPassword != "" {
		st.SMTPPassword = req.SMTPPassword
	}
	st.ApplySMTPProviderDefaults()

	target := strings.TrimSpace(req.Email)
	if target == "" {
		target = strings.TrimSpace(st.AuditEmailTo)
	}
	if target == "" {
		target = strings.TrimSpace(st.ArenaEmail)
	}
	if target == "" {
		writeError(w, http.StatusBadRequest, "enter a recipient email address (or set Center Email / Audit Email first)")
		return
	}
	if strings.TrimSpace(st.SMTPHost) == "" {
		writeError(w, http.StatusBadRequest, "SMTP Host is required (e.g. smtp.gmail.com)")
		return
	}

	cfg := smtpConfigFromSettings(st)
	arenaName := strings.TrimSpace(st.ArenaName)
	if arenaName == "" {
		arenaName = "PlayArena Center"
	}
	hHead, tHead := centerHeaderHTML(st, "SMTP Email Configuration Test", "TEST-EMAIL", time.Now().Format(time.RFC822))
	htmlBody := hHead + fmt.Sprintf(
		`<p style="font-size:14px;line-height:1.5;">Your SMTP mail server settings for <strong>%s</strong> are working correctly.</p>
		 <p style="font-size:12px;color:#475569;">Host: <code>%s:%d</code><br/>Sender: <code>%s</code></p></div>`,
		html.EscapeString(arenaName), html.EscapeString(cfg.Host), cfg.Port, html.EscapeString(cfg.From),
	)
	textBody := tHead + fmt.Sprintf(
		"Your SMTP mail server settings for %s are working correctly.\nHost: %s:%d\nSender: %s\n",
		arenaName, cfg.Host, cfg.Port, cfg.From,
	)
	subject := fmt.Sprintf("[%s] SMTP Test Email", arenaName)

	if err := s.htmlMailSender(cfg, target, st.ArenaEmail, subject, htmlBody, textBody); err != nil {
		log.Printf("[email] test email to %s via %s:%d failed: %v", target, cfg.Host, cfg.Port, err)
		s.audit(r, "email_failed", "settings", "smtp_test", "Test email to "+target+" failed: "+err.Error(), map[string]interface{}{
			"to": target, "host": cfg.Host, "port": cfg.Port, "error": err.Error(),
		})
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}

	s.audit(r, "email_sent", "settings", "smtp_test", "Sent SMTP test email to "+target, map[string]interface{}{
		"to": target, "host": cfg.Host, "port": cfg.Port,
	})
	writeJSON(w, http.StatusOK, map[string]string{
		"status": "Sent test email to " + target,
		"email":  target,
	})
}

func (s *Server) handlePlans(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		includeInactive := r.URL.Query().Get("include_inactive") == "true"
		plans, err := s.store.ListPlans(r.Context(), includeInactive)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, plans)
	case http.MethodPost:
		if getClaims(r).Role != "admin" {
			writeError(w, http.StatusForbidden, "admin role required")
			return
		}
		var p models.MembershipPlan
		if err := decodeJSON(r, &p); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		if strings.TrimSpace(p.Name) == "" {
			writeError(w, http.StatusBadRequest, "plan name is required")
			return
		}
		created, err := s.store.CreatePlan(r.Context(), p)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		s.audit(r, "create", "plan", created.ID, "Created membership plan: "+created.Name, map[string]interface{}{
			"zone_access": created.ZoneAccess, "duration_days": created.DurationDays, "price_cents": created.PriceCents, "currency": created.Currency,
		})
		writeJSON(w, http.StatusCreated, created)
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) handlePlanByID(w http.ResponseWriter, r *http.Request) {
	if getClaims(r).Role != "admin" {
		writeError(w, http.StatusForbidden, "admin role required")
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/api/v1/plans/")
	if id == "" {
		writeError(w, http.StatusBadRequest, "missing plan id")
		return
	}
	switch r.Method {
	case http.MethodPut:
		var p models.MembershipPlan
		if err := decodeJSON(r, &p); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		p.ID = id
		updated, err := s.store.UpdatePlan(r.Context(), p)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		s.audit(r, "update", "plan", updated.ID, "Updated membership plan: "+updated.Name, map[string]interface{}{
			"duration_days": updated.DurationDays, "price_cents": updated.PriceCents, "currency": updated.Currency, "active": updated.Active,
		})
		writeJSON(w, http.StatusOK, updated)
	case http.MethodPatch:
		var req struct {
			Active bool `json:"active"`
		}
		if err := decodeJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		updated, err := s.store.UpdatePlanActive(r.Context(), id, req.Active)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		s.audit(r, "status_change", "plan", updated.ID, "Changed plan status: "+updated.Name, map[string]interface{}{"active": updated.Active})
		writeJSON(w, http.StatusOK, updated)
	case http.MethodDelete:
		if err := s.store.DeletePlan(r.Context(), id); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				writeError(w, http.StatusNotFound, "plan not found")
				return
			}
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		s.audit(r, "delete", "plan", id, "Deleted membership plan "+id, nil)
		writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) handleMemberships(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		q := r.URL.Query()
		list, err := s.store.ListMemberships(r.Context(), q.Get("customer_id"), q.Get("status"))
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, list)
	case http.MethodPost:
		var m models.Membership
		if err := decodeJSON(r, &m); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		if m.CustomerID == "" || m.PlanID == "" {
			writeError(w, http.StatusBadRequest, "customer_id and plan_id are required")
			return
		}
		m.CreatedBy = getClaims(r).Username
		created, err := s.store.CreateMembership(r.Context(), m)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if strings.TrimSpace(created.CustomerEmail) != "" {
			created.EmailStatus = s.trySendMembershipInvoiceEmail(r.Context(), created, false, false)
		}
		s.audit(r, "create", "membership", created.ID, "Issued pass "+created.QRToken+" ("+created.PlanName+") to "+created.CustomerName, map[string]interface{}{
			"qr_token": created.QRToken, "customer_id": created.CustomerID, "plan_id": created.PlanID, "payment_method": created.PaymentMethod, "amount_paid_cents": created.AmountPaidCents,
		})
		writeJSON(w, http.StatusCreated, created)
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) handleMembershipByID(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api/v1/memberships/")
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		writeError(w, http.StatusBadRequest, "missing membership id")
		return
	}
	id := parts[0]

	if len(parts) == 2 && parts[1] == "renew" && r.Method == http.MethodPost {
		var req struct {
			NewEndDate        string `json:"new_end_date"`
			AddVisits         int    `json:"add_visits"`
			AmountCents       int    `json:"amount_cents"`
			CashTenderedCents int    `json:"cash_tendered_cents"`
			PaymentMethod     string `json:"payment_method"`
		}
		if err := decodeJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		if req.PaymentMethod == "" {
			req.PaymentMethod = "cash"
		}
		m, err := s.store.RenewMembership(r.Context(), id, req.NewEndDate, req.AddVisits, req.AmountCents, req.CashTenderedCents, req.PaymentMethod)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if strings.TrimSpace(m.CustomerEmail) != "" {
			m.EmailStatus = s.trySendMembershipInvoiceEmail(r.Context(), m, true, false)
		}
		s.audit(r, "renew", "membership", m.ID, "Renewed pass "+m.QRToken+" for "+m.CustomerName, map[string]interface{}{
			"end_date": m.EndDate, "remaining_visits": m.RemainingVisits, "amount_cents": req.AmountCents, "payment_method": req.PaymentMethod,
		})
		writeJSON(w, http.StatusOK, m)
		return
	}

	if len(parts) == 2 && parts[1] == "email" && r.Method == http.MethodPost {
		var req struct {
			Email string `json:"email"`
		}
		_ = decodeJSON(r, &req)
		m, err := s.store.GetMembershipByID(r.Context(), id)
		if err != nil {
			writeError(w, http.StatusNotFound, "membership not found")
			return
		}
		if strings.TrimSpace(req.Email) != "" {
			m.CustomerEmail = strings.TrimSpace(req.Email)
		}
		if strings.TrimSpace(m.CustomerEmail) == "" {
			writeError(w, http.StatusBadRequest, "member email address is required")
			return
		}
		status := s.trySendMembershipInvoiceEmail(r.Context(), m, false, true)
		if strings.HasPrefix(status, "Failed:") {
			writeError(w, http.StatusBadRequest, status)
			return
		}
		s.audit(r, "email", "membership", m.ID, "Sent membership invoice "+m.QRToken+" to "+m.CustomerEmail, nil)
		writeJSON(w, http.StatusOK, map[string]string{"status": status, "email": m.CustomerEmail})
		return
	}

	if len(parts) == 2 && parts[1] == "status" && (r.Method == http.MethodPatch || r.Method == http.MethodPost) {
		var req struct {
			Status string `json:"status"`
		}
		if err := decodeJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		m, err := s.store.UpdateMembershipStatus(r.Context(), id, req.Status)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		s.audit(r, "status_change", "membership", m.ID, "Changed pass "+m.QRToken+" status to "+m.Status, map[string]interface{}{"status": m.Status})
		writeJSON(w, http.StatusOK, m)
		return
	}

	if len(parts) == 1 && r.Method == http.MethodDelete {
		if err := s.store.DeleteMembership(r.Context(), id); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				writeError(w, http.StatusNotFound, "membership not found")
				return
			}
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		s.audit(r, "delete", "membership", id, "Deleted membership "+id, nil)
		writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
		return
	}

	if len(parts) == 1 && r.Method == http.MethodGet {
		m, err := s.store.GetMembershipByID(r.Context(), id)
		if err != nil {
			writeError(w, http.StatusNotFound, "membership not found")
			return
		}
		writeJSON(w, http.StatusOK, m)
		return
	}

	writeError(w, http.StatusMethodNotAllowed, "unsupported route")
}

func (s *Server) handleQRImage(w http.ResponseWriter, r *http.Request) {
	token := strings.TrimSpace(r.URL.Query().Get("token"))
	if token == "" {
		writeError(w, http.StatusBadRequest, "token query parameter is required")
		return
	}
	png, err := qrcode.Encode(token, qrcode.Medium, 256)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to generate QR code")
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	_, _ = w.Write(png)
}

func (s *Server) handleAccessScan(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req models.ScanRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	resp, err := s.store.ProcessQRScan(r.Context(), req, getClaims(r).Username)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	auditAction := "qr_scan_granted"
	if !resp.Allowed {
		auditAction = "qr_scan_denied"
	}
	entityID := req.QRToken
	if resp.Membership != nil {
		entityID = resp.Membership.QRToken
	}
	s.audit(r, auditAction, "access", entityID, resp.Message, map[string]interface{}{
		"zone_id": resp.ZoneID, "action_taken": resp.ActionTaken, "scanner_mode": req.ScannerMode, "allowed": resp.Allowed,
	})
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleForceCheckout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	var req struct {
		CustomerID string `json:"customer_id"`
		ZoneID     string `json:"zone_id"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if err := s.store.ForceCheckOut(r.Context(), req.CustomerID, req.ZoneID, getClaims(r).Username); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.audit(r, "checkout", "access", req.CustomerID, "Manual check-out from "+req.ZoneID+" for "+req.CustomerID, map[string]interface{}{
		"customer_id": req.CustomerID, "zone_id": req.ZoneID,
	})
	writeJSON(w, http.StatusOK, map[string]string{"status": "checked_out"})
}

func (s *Server) handleActiveOccupants(w http.ResponseWriter, r *http.Request) {
	list, err := s.store.ListActiveOccupants(r.Context(), r.URL.Query().Get("zone_id"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleAccessLogs(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	list, err := s.store.ListAccessLogs(r.Context(), r.URL.Query().Get("zone_id"), limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleMaintTasks(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		q := r.URL.Query()
		list, err := s.store.ListMaintenanceTasks(r.Context(), q.Get("zone_id"), q.Get("status"))
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, list)
	case http.MethodPost:
		var t models.MaintenanceTask
		if err := decodeJSON(r, &t); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		if t.Title == "" || t.ZoneID == "" || t.Category == "" {
			writeError(w, http.StatusBadRequest, "title, zone_id, and category are required")
			return
		}
		t.CreatedBy = getClaims(r).Username
		created, err := s.store.CreateMaintenanceTask(r.Context(), t)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		s.audit(r, "create", "maintenance_task", created.ID, "Created maintenance task: "+created.Title+" ("+created.ZoneID+")", map[string]interface{}{
			"zone_id": created.ZoneID, "category": created.Category, "priority": created.Priority,
		})
		writeJSON(w, http.StatusCreated, created)
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) handleMaintTaskByID(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPatch && r.Method != http.MethodPut {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/api/v1/maintenance/tasks/")
	var req struct {
		Status string `json:"status"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	updated, err := s.store.UpdateMaintenanceTaskStatus(r.Context(), id, req.Status)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.audit(r, "status_change", "maintenance_task", updated.ID, "Updated task "+updated.Title+" to "+updated.Status, map[string]interface{}{"status": updated.Status})
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleMaintLogs(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		list, err := s.store.ListMaintenanceLogs(r.Context(), r.URL.Query().Get("zone_id"), limit)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, list)
	case http.MethodPost:
		var l models.MaintenanceLog
		if err := decodeJSON(r, &l); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		if l.ZoneID == "" || l.LogType == "" {
			writeError(w, http.StatusBadRequest, "zone_id and log_type are required")
			return
		}
		claims := getClaims(r)
		l.EmployeeID = claims.EmployeeID
		l.EmployeeName = claims.FullName
		created, err := s.store.CreateMaintenanceLog(r.Context(), l)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		s.audit(r, "create", "maintenance_log", created.ID, "Logged "+created.LogType+" in "+created.ZoneID+" ("+created.SafetyStatus+")", map[string]interface{}{
			"zone_id": created.ZoneID, "log_type": created.LogType, "safety_status": created.SafetyStatus,
			"chlorine_ppm": created.ChlorinePPM, "ph_level": created.PHLevel, "water_temp_c": created.WaterTempC,
		})
		writeJSON(w, http.StatusCreated, created)
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) handleEmployees(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		list, err := s.store.ListEmployees(r.Context())
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if claims := getClaims(r); claims == nil || claims.Role != "admin" {
			redacted := make([]models.Employee, 0, len(list))
			for _, emp := range list {
				redacted = append(redacted, models.Employee{
					ID:       emp.ID,
					Username: emp.Username,
					FullName: emp.FullName,
					Role:     emp.Role,
					Active:   emp.Active,
				})
			}
			writeJSON(w, http.StatusOK, redacted)
			return
		}
		writeJSON(w, http.StatusOK, list)
	case http.MethodPost:
		if getClaims(r).Role != "admin" {
			writeError(w, http.StatusForbidden, "admin role required")
			return
		}
		var req struct {
			Username           string `json:"username"`
			FullName           string `json:"full_name"`
			Email              string `json:"email"`
			Phone              string `json:"phone"`
			Role               string `json:"role"`
			PhotoData          string `json:"photo_data"`
			AadhaarNumber      string `json:"aadhaar_number"`
			AadhaarCopyData    string `json:"aadhaar_copy_data"`
			MonthlySalaryCents int    `json:"monthly_salary_cents"`
			Password           string `json:"password"`
		}
		if err := decodeJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		if req.Username == "" || req.FullName == "" || req.Password == "" || req.Role == "" {
			writeError(w, http.StatusBadRequest, "username, full_name, role, and password are required")
			return
		}
		hash, err := auth.HashPassword(req.Password)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "failed to hash password")
			return
		}
		created, err := s.store.CreateEmployee(r.Context(), models.Employee{
			Username: req.Username, FullName: req.FullName, Email: req.Email,
			Phone: req.Phone, Role: req.Role, PhotoData: req.PhotoData,
			AadhaarNumber: req.AadhaarNumber, AadhaarCopyData: req.AadhaarCopyData,
			MonthlySalaryCents: req.MonthlySalaryCents, PasswordHash: hash,
		})
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		s.audit(r, "create", "employee", created.ID, "Created staff account: "+created.FullName+" ("+created.Username+", "+created.Role+")", map[string]interface{}{
			"username": created.Username, "role": created.Role, "has_photo": created.PhotoData != "", "has_aadhaar": created.AadhaarCopyData != "" || created.AadhaarNumber != "",
		})
		writeJSON(w, http.StatusCreated, created)
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) handleEmployeeByID(w http.ResponseWriter, r *http.Request) {
	if getClaims(r).Role != "admin" {
		writeError(w, http.StatusForbidden, "admin role required")
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/api/v1/employees/")
	if id == "" {
		writeError(w, http.StatusBadRequest, "missing employee id")
		return
	}
	switch r.Method {
	case http.MethodPut:
		var req struct {
			Username           string `json:"username"`
			FullName           string `json:"full_name"`
			Email              string `json:"email"`
			Phone              string `json:"phone"`
			Role               string `json:"role"`
			PhotoData          string `json:"photo_data"`
			AadhaarNumber      string `json:"aadhaar_number"`
			AadhaarCopyData    string `json:"aadhaar_copy_data"`
			MonthlySalaryCents int    `json:"monthly_salary_cents"`
			Active             bool   `json:"active"`
			Password           string `json:"password"`
		}
		if err := decodeJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		if strings.TrimSpace(req.Username) == "" || strings.TrimSpace(req.FullName) == "" || req.Role == "" {
			writeError(w, http.StatusBadRequest, "username, full_name, and role are required")
			return
		}
		var hash string
		if strings.TrimSpace(req.Password) != "" {
			var err error
			hash, err = auth.HashPassword(req.Password)
			if err != nil {
				writeError(w, http.StatusInternalServerError, "failed to hash password")
				return
			}
		}
		updated, err := s.store.UpdateEmployee(r.Context(), models.Employee{
			ID: id, Username: req.Username, FullName: req.FullName, Email: req.Email,
			Phone: req.Phone, Role: req.Role, PhotoData: req.PhotoData,
			AadhaarNumber: req.AadhaarNumber, AadhaarCopyData: req.AadhaarCopyData,
			MonthlySalaryCents: req.MonthlySalaryCents, Active: req.Active, PasswordHash: hash,
		})
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		s.audit(r, "update", "employee", updated.ID, "Updated staff account: "+updated.FullName+" ("+updated.Role+")", map[string]interface{}{
			"username": updated.Username, "role": updated.Role, "active": updated.Active,
			"password_changed": hash != "", "has_photo": updated.PhotoData != "", "has_aadhaar": updated.AadhaarCopyData != "" || updated.AadhaarNumber != "",
		})
		writeJSON(w, http.StatusOK, updated)
	case http.MethodPatch:
		var req struct {
			Active bool `json:"active"`
		}
		if err := decodeJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		if err := s.store.UpdateEmployeeActive(r.Context(), id, req.Active); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		s.audit(r, "status_change", "employee", id, "Changed staff active status", map[string]interface{}{"active": req.Active})
		writeJSON(w, http.StatusOK, map[string]interface{}{"id": id, "active": req.Active})
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) handleMobilePass(w http.ResponseWriter, r *http.Request) {
	qr := strings.TrimSpace(r.URL.Query().Get("qr"))
	phone := strings.TrimSpace(r.URL.Query().Get("phone"))
	if qr == "" && phone == "" {
		writeError(w, http.StatusBadRequest, "provide qr or phone parameter")
		return
	}
	var resp *models.MobilePassResponse
	var err error
	if qr != "" {
		resp, err = s.store.GetMobilePassByQR(r.Context(), qr)
	} else {
		resp, err = s.store.GetMobilePassByPhone(r.Context(), phone)
	}
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "no pass found for that QR code or phone number")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleWalkIns(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		list, err := s.store.ListWalkIns(r.Context(), r.URL.Query().Get("status"), limit)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, list)
	case http.MethodPost:
		var req models.WalkInEntry
		if err := decodeJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		req.CreatedBy = getClaims(r).Username
		created, err := s.store.CreateWalkIn(r.Context(), req)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if strings.TrimSpace(created.GuardianEmail) != "" {
			created.EmailStatus = s.trySendWalkInInvoiceEmail(r.Context(), created, false)
		}
		s.audit(r, "create", "walkin", created.ID,
			"Walk-in entry & bill "+created.BillNumber+" for "+created.GuardianName+" ("+strconv.Itoa(created.KidsCount)+" kids, "+created.ZoneAccess+")",
			map[string]interface{}{
				"bill_number": created.BillNumber, "guardian_phone": created.GuardianPhone, "guardian_email": created.GuardianEmail,
				"kids_names": created.KidsNames, "kids_count": created.KidsCount, "adults_count": created.AdultsCount,
				"zone_access": created.ZoneAccess, "food_items": created.FoodItems, "food_total_cents": created.FoodTotalCents,
				"total_cents": created.TotalCents, "currency": created.Currency,
				"payment_method": created.PaymentMethod,
			},
		)
		writeJSON(w, http.StatusCreated, created)
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) handleWalkInByID(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api/v1/walkins/")
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) == 2 && parts[1] == "email" && r.Method == http.MethodPost {
		var req struct {
			Email string `json:"email"`
		}
		_ = decodeJSON(r, &req)
		list, err := s.store.ListWalkIns(r.Context(), "", 500)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		var target *models.WalkInEntry
		for i := range list {
			if list[i].ID == parts[0] {
				target = &list[i]
				break
			}
		}
		if target == nil {
			writeError(w, http.StatusNotFound, "walk-in bill not found")
			return
		}
		if strings.TrimSpace(req.Email) != "" {
			target.GuardianEmail = strings.TrimSpace(req.Email)
		}
		if strings.TrimSpace(target.GuardianEmail) == "" {
			writeError(w, http.StatusBadRequest, "guardian email address is required")
			return
		}
		status := s.trySendWalkInInvoiceEmail(r.Context(), target, true)
		if strings.HasPrefix(status, "Failed:") {
			writeError(w, http.StatusBadRequest, status)
			return
		}
		s.audit(r, "email", "walkin", target.ID, "Emailed walk-in invoice "+target.BillNumber+" to "+target.GuardianEmail, nil)
		writeJSON(w, http.StatusOK, map[string]string{"status": status, "email": target.GuardianEmail})
		return
	}
	if len(parts) == 2 && parts[1] == "checkout" && r.Method == http.MethodPost {
		updated, err := s.store.CheckOutWalkIn(r.Context(), parts[0])
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		s.audit(r, "checkout", "walkin", updated.ID, "Walk-in checked out: "+updated.GuardianName+" ("+updated.BillNumber+")", map[string]interface{}{
			"bill_number": updated.BillNumber, "kids_count": updated.KidsCount,
		})
		writeJSON(w, http.StatusOK, updated)
		return
	}
	writeError(w, http.StatusMethodNotAllowed, "unsupported route")
}

func (s *Server) handleFoodItems(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		includeUnavailable := r.URL.Query().Get("include_unavailable") == "true"
		items, err := s.store.ListFoodItems(r.Context(), includeUnavailable)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, items)
	case http.MethodPost:
		if getClaims(r).Role != "admin" {
			writeError(w, http.StatusForbidden, "admin role required to modify menu items")
			return
		}
		var item models.FoodItem
		if err := decodeJSON(r, &item); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		created, err := s.store.CreateFoodItem(r.Context(), item)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		s.audit(r, "create", "food_item", created.ID, "Added menu item: "+created.Name+" ("+created.Category+")", map[string]interface{}{
			"price_cents": created.PriceCents, "category": created.Category,
		})
		writeJSON(w, http.StatusCreated, created)
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) handleFoodItemByID(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(strings.TrimPrefix(r.URL.Path, "/api/v1/food/items/"))
	if id == "" || strings.Contains(id, "/") {
		writeError(w, http.StatusBadRequest, "invalid food item id")
		return
	}
	switch r.Method {
	case http.MethodPut:
		var item models.FoodItem
		if err := decodeJSON(r, &item); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		item.ID = id
		updated, err := s.store.UpdateFoodItem(r.Context(), item)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				writeError(w, http.StatusNotFound, "food item not found")
				return
			}
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		s.audit(r, "update", "food_item", updated.ID, "Updated menu item: "+updated.Name, map[string]interface{}{
			"price_cents": updated.PriceCents, "available": updated.Available,
		})
		writeJSON(w, http.StatusOK, updated)
	case http.MethodDelete:
		if err := s.store.DeleteFoodItem(r.Context(), id); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				writeError(w, http.StatusNotFound, "food item not found")
				return
			}
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		s.audit(r, "delete", "food_item", id, "Removed menu item "+id, nil)
		writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) handleFoodOrders(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		list, err := s.store.ListFoodOrders(r.Context(), limit)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, list)
	case http.MethodPost:
		var req models.FoodOrder
		if err := decodeJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		req.CreatedBy = getClaims(r).Username
		created, err := s.store.CreateFoodOrder(r.Context(), req)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		s.audit(r, "create", "food_order", created.ID, "Food order "+created.OrderNumber+" for "+created.CustomerName, map[string]interface{}{
			"order_number": created.OrderNumber, "items": created.Items, "total_cents": created.TotalCents, "payment_method": created.PaymentMethod,
		})
		writeJSON(w, http.StatusCreated, created)
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) handlePartyAvailability(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	q := r.URL.Query()
	resp, err := s.store.CheckPartyAvailability(r.Context(), q.Get("date"), q.Get("start_time"), q.Get("end_time"), q.Get("zone_access"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handlePartyBookings(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		q := r.URL.Query()
		limit, _ := strconv.Atoi(q.Get("limit"))
		list, err := s.store.ListPartyBookings(r.Context(), q.Get("date"), q.Get("status"), limit)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, list)
	case http.MethodPost:
		var req models.PartyBooking
		if err := decodeJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		req.CreatedBy = getClaims(r).Username
		created, err := s.store.CreatePartyBooking(r.Context(), req)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if strings.TrimSpace(created.HostEmail) != "" {
			created.EmailStatus = s.trySendPartyBookingEmail(r.Context(), created, false)
		}
		s.audit(r, "create", "party_booking", created.ID,
			"Birthday booking "+created.BookingNumber+" for "+created.HostName+" on "+created.PartyDate+" ("+created.StartTime+"-"+created.EndTime+")",
			map[string]interface{}{
				"booking_number": created.BookingNumber, "party_date": created.PartyDate,
				"start_time": created.StartTime, "end_time": created.EndTime,
				"zone_access": created.ZoneAccess, "total_cents": created.TotalCents,
			},
		)
		writeJSON(w, http.StatusCreated, created)
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) handlePartyBookingByID(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api/v1/parties/")
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) == 2 && parts[1] == "status" && r.Method == http.MethodPatch {
		var req struct {
			Status string `json:"status"`
		}
		if err := decodeJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		updated, err := s.store.UpdatePartyBookingStatus(r.Context(), parts[0], req.Status)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				writeError(w, http.StatusNotFound, "party booking not found")
				return
			}
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		s.audit(r, "status_change", "party_booking", updated.ID, "Updated birthday booking "+updated.BookingNumber+" to "+updated.Status, map[string]interface{}{
			"status": updated.Status, "party_date": updated.PartyDate,
		})
		writeJSON(w, http.StatusOK, updated)
		return
	}
	if len(parts) == 2 && parts[1] == "email" && r.Method == http.MethodPost {
		var req struct {
			Email string `json:"email"`
		}
		_ = decodeJSON(r, &req)
		list, err := s.store.ListPartyBookings(r.Context(), "", "", 500)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		var target *models.PartyBooking
		for i := range list {
			if list[i].ID == parts[0] {
				target = &list[i]
				break
			}
		}
		if target == nil {
			writeError(w, http.StatusNotFound, "party booking not found")
			return
		}
		if strings.TrimSpace(req.Email) != "" {
			target.HostEmail = strings.TrimSpace(req.Email)
		}
		if strings.TrimSpace(target.HostEmail) == "" {
			writeError(w, http.StatusBadRequest, "host email address is required")
			return
		}
		status := s.trySendPartyBookingEmail(r.Context(), target, true)
		if strings.HasPrefix(status, "Failed:") {
			writeError(w, http.StatusBadGateway, status)
			return
		}
		s.audit(r, "email", "party_booking", target.ID, "Emailed birthday booking confirmation "+target.BookingNumber+" to "+target.HostEmail, nil)
		writeJSON(w, http.StatusOK, map[string]string{"status": status, "email": target.HostEmail})
		return
	}
	writeError(w, http.StatusMethodNotAllowed, "unsupported route")
}

func (s *Server) handleFinanceReport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	period := r.URL.Query().Get("period")
	report, err := s.store.GetFinanceReport(r.Context(), period)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, report)
}

func (s *Server) handleExpenses(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		list, err := s.store.ListExpenses(r.Context(), r.URL.Query().Get("category"), limit)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, list)
	case http.MethodPost:
		var exp models.Expense
		if err := decodeJSON(r, &exp); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		exp.CreatedBy = getClaims(r).Username
		created, err := s.store.CreateExpense(r.Context(), exp)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		s.audit(r, "create", "expense", created.ID,
			"Recorded "+created.Category+" voucher "+created.VoucherNumber+": "+created.Title,
			map[string]interface{}{
				"voucher_number": created.VoucherNumber, "category": created.Category,
				"employee_id": created.EmployeeID, "amount_cents": created.AmountCents,
				"currency": created.Currency, "expense_date": created.ExpenseDate,
			},
		)
		writeJSON(w, http.StatusCreated, created)
	default:
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) handleExpenseByID(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if getClaims(r).Role != "admin" {
		writeError(w, http.StatusForbidden, "admin role required")
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/api/v1/expenses/")
	if id == "" {
		writeError(w, http.StatusBadRequest, "missing expense id")
		return
	}
	if err := s.store.DeleteExpense(r.Context(), id); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.audit(r, "delete", "expense", id, "Deleted expense/salary voucher "+id, nil)
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

// --- Customer Registration & Invoice Email Notifications ---

func fmtMoneyCents(st *models.ArenaSettings, cents int) string {
	sym := "₹"
	if st != nil && strings.TrimSpace(st.CurrencySymbol) != "" {
		sym = st.CurrencySymbol
	}
	if cents%100 == 0 {
		return fmt.Sprintf("%s%d", sym, cents/100)
	}
	return fmt.Sprintf("%s%.2f", sym, float64(cents)/100.0)
}

func formatPaymentModeName(pm string) string {
	switch strings.ToLower(strings.TrimSpace(pm)) {
	case "cash":
		return "Cash"
	case "upi":
		return "UPI / QR Pay"
	case "card":
		return "Card"
	case "bank_transfer":
		return "Bank Transfer"
	case "online":
		return "Online"
	default:
		if pm == "" {
			return "Cash"
		}
		return strings.ToUpper(pm)
	}
}

func centerHeaderHTML(st *models.ArenaSettings, subtitle, refNumber, dateStr string) (htmlHeader, textHeader string) {
	name := "PlayArena Center"
	var addr, phone, email string
	if st != nil {
		if strings.TrimSpace(st.ArenaName) != "" {
			name = st.ArenaName
		}
		addr = strings.TrimSpace(st.ArenaAddress)
		phone = strings.TrimSpace(st.ArenaPhone)
		email = strings.TrimSpace(st.ArenaEmail)
	}
	var meta []string
	if addr != "" {
		meta = append(meta, addr)
	}
	if phone != "" {
		meta = append(meta, "Tel: "+phone)
	}
	if email != "" {
		meta = append(meta, "Email: "+email)
	}
	metaLine := strings.Join(meta, " | ")
	htmlHeader = fmt.Sprintf(
		`<div style="font-family:Arial,sans-serif;max-width:600px;margin:0 auto;border:1px solid #e2e8f0;border-radius:10px;padding:20px;color:#0f172a;">
		   <div style="text-align:center;border-bottom:2px dashed #cbd5e1;padding-bottom:12px;margin-bottom:14px;">
		     <h2 style="margin:0;color:#0284c7;">%s</h2>
		     <div style="font-size:12px;color:#475569;margin-top:4px;">%s</div>
		     <div style="font-size:13px;color:#334155;margin-top:6px;"><strong>%s</strong> · %s</div>
		     <div style="font-family:monospace;font-size:14px;font-weight:bold;margin-top:4px;">%s</div>
		   </div>`,
		html.EscapeString(name), html.EscapeString(metaLine), html.EscapeString(subtitle), html.EscapeString(dateStr), html.EscapeString(refNumber),
	)
	textHeader = fmt.Sprintf("%s\n%s\n%s (%s)\nRef: %s\n----------------------------------------\n", name, metaLine, subtitle, dateStr, refNumber)
	return htmlHeader, textHeader
}

func (s *Server) sendCustomerHTML(ctx context.Context, toEmail, subject, htmlBody, textBody string, strict bool) string {
	st, err := s.store.GetSettings(ctx)
	if err != nil {
		return "Failed: settings unavailable"
	}
	if !strict && !st.CustomerEmailEnabled {
		return "Skipped (customer email disabled)"
	}
	if strings.TrimSpace(st.SMTPHost) == "" {
		if strict {
			return "Failed: SMTP host is not configured in Admin settings"
		}
		return "Skipped (SMTP not configured)"
	}
	cfg := smtpConfigFromSettings(st)
	if err := s.htmlMailSender(cfg, toEmail, st.ArenaEmail, subject, htmlBody, textBody); err != nil {
		log.Printf("[email] send to %s failed: %v", toEmail, err)
		_ = s.store.RecordAudit(ctx, models.AuditLog{
			ActorUsername: "system",
			Action:        "email_failed",
			EntityType:    "email",
			EntityID:      toEmail,
			Summary:       fmt.Sprintf("Email %q to %s failed: %s", subject, toEmail, err.Error()),
			DetailsJSON:   "{}",
		})
		return "Failed: " + err.Error()
	}
	return "Sent to " + toEmail
}

func (s *Server) trySendRegistrationEmail(ctx context.Context, c *models.Customer, strict bool) string {
	st, _ := s.store.GetSettings(ctx)
	arenaName := "PlayArena Center"
	if st != nil && strings.TrimSpace(st.ArenaName) != "" {
		arenaName = st.ArenaName
	}
	hHead, tHead := centerHeaderHTML(st, "Member Registration Confirmation", c.ID, c.CreatedAt)
	waiverText := "Pending"
	if c.WaiverSigned {
		waiverText = "Signed"
	}
	htmlBody := hHead + fmt.Sprintf(
		`<p>Dear <strong>%s</strong>,</p>
		 <p>Welcome to <strong>%s</strong>! Your member registration is confirmed.</p>
		 <table style="width:100%%;border-collapse:collapse;font-size:13px;margin:10px 0;">
		   <tr><td style="padding:5px 0;color:#475569;">Member Name</td><td><strong>%s</strong></td></tr>
		   <tr><td style="padding:5px 0;color:#475569;">Registered Phone</td><td>%s</td></tr>
		   <tr><td style="padding:5px 0;color:#475569;">Email</td><td>%s</td></tr>
		   <tr><td style="padding:5px 0;color:#475569;">Liability Waiver</td><td>%s</td></tr>
		 </table>
		 <p style="font-size:12px;color:#475569;">Once a membership pass is issued, view your digital QR pass anytime on our Member Mobile Portal using your phone number.</p>
		</div>`,
		html.EscapeString(c.FullName), html.EscapeString(arenaName),
		html.EscapeString(c.FullName), html.EscapeString(c.Phone), html.EscapeString(c.Email), html.EscapeString(waiverText),
	)
	textBody := tHead + fmt.Sprintf(
		"Welcome to %s, %s!\nPhone: %s\nEmail: %s\nWaiver: %s\n",
		arenaName, c.FullName, c.Phone, c.Email, waiverText,
	)
	subject := fmt.Sprintf("[%s] Welcome! Member Registration Confirmed", arenaName)
	return s.sendCustomerHTML(ctx, c.Email, subject, htmlBody, textBody, strict)
}

func (s *Server) trySendMembershipInvoiceEmail(ctx context.Context, m *models.Membership, renewal, strict bool) string {
	st, _ := s.store.GetSettings(ctx)
	arenaName := "PlayArena Center"
	if st != nil && strings.TrimSpace(st.ArenaName) != "" {
		arenaName = st.ArenaName
	}
	subtitle := "Membership Tax Invoice / Receipt"
	if renewal {
		subtitle = "Membership Renewal Invoice"
	}
	hHead, tHead := centerHeaderHTML(st, subtitle, m.QRToken, m.UpdatedAt)
	visitsLabel := "Unlimited"
	if m.RemainingVisits >= 0 {
		visitsLabel = strconv.Itoa(m.RemainingVisits)
	}
	pmLabel := formatPaymentModeName(m.PaymentMethod)
	cashHTML, cashText := "", ""
	if strings.EqualFold(m.PaymentMethod, "cash") || m.CashTenderedCents > 0 {
		tend := m.CashTenderedCents
		if tend <= 0 {
			tend = m.AmountPaidCents
		}
		cashHTML = fmt.Sprintf(`<tr><td style="padding:5px 0;color:#475569;">Cash Given / Change Returned</td><td>%s / %s</td></tr>`,
			html.EscapeString(fmtMoneyCents(st, tend)), html.EscapeString(fmtMoneyCents(st, m.CashChangeCents)))
		cashText = fmt.Sprintf("Cash Given: %s | Change Returned: %s\n", fmtMoneyCents(st, tend), fmtMoneyCents(st, m.CashChangeCents))
	}
	htmlBody := hHead + fmt.Sprintf(
		`<table style="width:100%%;border-collapse:collapse;font-size:13px;">
		   <tr><td style="padding:5px 0;color:#475569;">Member</td><td><strong>%s</strong> (%s)</td></tr>
		   <tr><td style="padding:5px 0;color:#475569;">Membership Plan</td><td>%s</td></tr>
		   <tr><td style="padding:5px 0;color:#475569;">Linked Facilities</td><td>%s</td></tr>
		   <tr><td style="padding:5px 0;color:#475569;">Valid Period</td><td>%s to %s</td></tr>
		   <tr><td style="padding:5px 0;color:#475569;">Visits Remaining</td><td>%s</td></tr>
		   <tr><td style="padding:5px 0;color:#475569;">Mode of Payment</td><td><strong>%s</strong></td></tr>
		   %s
		   <tr style="border-top:2px dashed #cbd5e1;font-size:16px;"><td style="padding-top:10px;"><strong>TOTAL PAID</strong></td><td style="padding-top:10px;"><strong>%s</strong></td></tr>
		 </table>
		</div>`,
		html.EscapeString(m.CustomerName), html.EscapeString(m.CustomerPhone),
		html.EscapeString(m.PlanName), html.EscapeString(strings.ReplaceAll(m.ZoneAccess, ",", " + ")),
		html.EscapeString(m.StartDate), html.EscapeString(m.EndDate), html.EscapeString(visitsLabel),
		html.EscapeString(pmLabel), cashHTML, html.EscapeString(fmtMoneyCents(st, m.AmountPaidCents)),
	)
	textBody := tHead + fmt.Sprintf(
		"Member: %s (%s)\nPlan: %s\nFacilities: %s\nValid: %s to %s\nVisits: %s\nMode of Payment: %s\n%sTOTAL PAID: %s\n",
		m.CustomerName, m.CustomerPhone, m.PlanName, m.ZoneAccess, m.StartDate, m.EndDate, visitsLabel,
		pmLabel, cashText, fmtMoneyCents(st, m.AmountPaidCents),
	)
	subject := fmt.Sprintf("[%s] %s — %s", arenaName, subtitle, m.QRToken)
	return s.sendCustomerHTML(ctx, m.CustomerEmail, subject, htmlBody, textBody, strict)
}

func (s *Server) trySendWalkInInvoiceEmail(ctx context.Context, w *models.WalkInEntry, strict bool) string {
	st, _ := s.store.GetSettings(ctx)
	arenaName := "PlayArena Center"
	if st != nil && strings.TrimSpace(st.ArenaName) != "" {
		arenaName = st.ArenaName
	}
	hHead, tHead := centerHeaderHTML(st, "Walk-In Entry Invoice / Receipt", w.BillNumber, w.CheckedInAt)
	pmLabel := formatPaymentModeName(w.PaymentMethod)
	cashHTML, cashText := "", ""
	if strings.EqualFold(w.PaymentMethod, "cash") || w.CashTenderedCents > 0 {
		tend := w.CashTenderedCents
		if tend <= 0 {
			tend = w.TotalCents
		}
		cashHTML = fmt.Sprintf(`<tr><td style="padding:5px 0;color:#475569;">Cash Given / Change Returned</td><td>%s / %s</td></tr>`,
			html.EscapeString(fmtMoneyCents(st, tend)), html.EscapeString(fmtMoneyCents(st, w.CashChangeCents)))
		cashText = fmt.Sprintf("Cash Given: %s | Change Returned: %s\n", fmtMoneyCents(st, tend), fmtMoneyCents(st, w.CashChangeCents))
	}
	discHTML, discText := "", ""
	if w.DiscountCents > 0 {
		discHTML = fmt.Sprintf(`<tr><td style="padding:5px 0;color:#059669;">Discount (%.0f%%)</td><td style="color:#059669;">-%s</td></tr>`, w.DiscountPercent, html.EscapeString(fmtMoneyCents(st, w.DiscountCents)))
		discText = fmt.Sprintf("Discount (%.0f%%): -%s\n", w.DiscountPercent, fmtMoneyCents(st, w.DiscountCents))
	}
	foodHTML, foodText := "", ""
	if len(w.FoodItems) > 0 {
		var parts []string
		for _, fi := range w.FoodItems {
			parts = append(parts, fmt.Sprintf("%dx %s (%s)", fi.Qty, fi.Name, fmtMoneyCents(st, fi.LineTotalCents)))
		}
		joined := strings.Join(parts, ", ")
		foodHTML = fmt.Sprintf(`<tr><td style="padding:5px 0;color:#475569;">Food &amp; Drinks (%s)</td><td>%s</td></tr>`,
			html.EscapeString(fmtMoneyCents(st, w.FoodTotalCents)), html.EscapeString(joined))
		foodText = fmt.Sprintf("Food & Drinks (%s): %s\n", fmtMoneyCents(st, w.FoodTotalCents), joined)
	}
	htmlBody := hHead + fmt.Sprintf(
		`<table style="width:100%%;border-collapse:collapse;font-size:13px;">
		   <tr><td style="padding:5px 0;color:#475569;">Guardian</td><td><strong>%s</strong> (%s)</td></tr>
		   <tr><td style="padding:5px 0;color:#475569;">Kids Attending (%d)</td><td>%s</td></tr>
		   <tr><td style="padding:5px 0;color:#475569;">Facility Access</td><td>%s</td></tr>
		   %s
		   %s
		   <tr><td style="padding:5px 0;color:#475569;">Mode of Payment</td><td><strong>%s</strong></td></tr>
		   %s
		   <tr style="border-top:2px dashed #cbd5e1;font-size:16px;"><td style="padding-top:10px;"><strong>TOTAL PAID</strong></td><td style="padding-top:10px;"><strong>%s</strong></td></tr>
		 </table>
		</div>`,
		html.EscapeString(w.GuardianName), html.EscapeString(w.GuardianPhone),
		w.KidsCount, html.EscapeString(strings.Join(w.KidsNames, ", ")),
		html.EscapeString(strings.ReplaceAll(w.ZoneAccess, "_", " ")),
		discHTML, foodHTML, html.EscapeString(pmLabel), cashHTML, html.EscapeString(fmtMoneyCents(st, w.TotalCents)),
	)
	textBody := tHead + fmt.Sprintf(
		"Guardian: %s (%s)\nKids (%d): %s\nFacility: %s\n%s%sMode of Payment: %s\n%sTOTAL PAID: %s\n",
		w.GuardianName, w.GuardianPhone, w.KidsCount, strings.Join(w.KidsNames, ", "), w.ZoneAccess,
		discText, foodText, pmLabel, cashText, fmtMoneyCents(st, w.TotalCents),
	)
	subject := fmt.Sprintf("[%s] Invoice %s", arenaName, w.BillNumber)
	return s.sendCustomerHTML(ctx, w.GuardianEmail, subject, htmlBody, textBody, strict)
}

func (s *Server) trySendPartyBookingEmail(ctx context.Context, b *models.PartyBooking, strict bool) string {
	st, _ := s.store.GetSettings(ctx)
	arenaName := "PlayArena Center"
	if st != nil && strings.TrimSpace(st.ArenaName) != "" {
		arenaName = st.ArenaName
	}
	hHead, tHead := centerHeaderHTML(st, "Birthday Party Club Booking & Receipt", b.BookingNumber, b.PartyDate+" "+b.StartTime+"-"+b.EndTime)
	pmLabel := formatPaymentModeName(b.PaymentMethod)
	cashHTML, cashText := "", ""
	if strings.EqualFold(b.PaymentMethod, "cash") || b.CashTenderedCents > 0 {
		tend := b.CashTenderedCents
		if tend <= 0 {
			tend = b.TotalCents
		}
		cashHTML = fmt.Sprintf(`<tr><td style="padding:5px 0;color:#475569;">Cash Given / Change</td><td>%s / %s</td></tr>`,
			html.EscapeString(fmtMoneyCents(st, tend)), html.EscapeString(fmtMoneyCents(st, b.CashChangeCents)))
		cashText = fmt.Sprintf("Cash Given: %s | Change: %s\n", fmtMoneyCents(st, tend), fmtMoneyCents(st, b.CashChangeCents))
	}
	kidLine := b.BirthdayKidName
	if b.BirthdayKidAge > 0 {
		kidLine = fmt.Sprintf("%s (Age %d)", b.BirthdayKidName, b.BirthdayKidAge)
	}
	foodHTML, foodText := "", ""
	if len(b.FoodItems) > 0 {
		var parts []string
		for _, fi := range b.FoodItems {
			parts = append(parts, fmt.Sprintf("%dx %s", fi.Qty, fi.Name))
		}
		joined := strings.Join(parts, ", ")
		foodHTML = fmt.Sprintf(`<tr><td style="padding:5px 0;color:#475569;">Add-on Food (%s)</td><td>%s</td></tr>`,
			html.EscapeString(fmtMoneyCents(st, b.FoodTotalCents)), html.EscapeString(joined))
		foodText = fmt.Sprintf("Add-on Food (%s): %s\n", fmtMoneyCents(st, b.FoodTotalCents), joined)
	}
	htmlBody := hHead + fmt.Sprintf(
		`<table style="width:100%%;border-collapse:collapse;font-size:13px;">
		   <tr><td style="padding:5px 0;color:#475569;">Host</td><td><strong>%s</strong> (%s)</td></tr>
		   <tr><td style="padding:5px 0;color:#475569;">Birthday Star</td><td>%s</td></tr>
		   <tr><td style="padding:5px 0;color:#475569;">Date &amp; Time</td><td><strong>%s</strong> (%s – %s)</td></tr>
		   <tr><td style="padding:5px 0;color:#475569;">Facilities Reserved</td><td>%s (%d guests)</td></tr>
		   %s
		   <tr><td style="padding:5px 0;color:#475569;">Mode of Payment</td><td><strong>%s</strong></td></tr>
		   %s
		   <tr style="border-top:2px dashed #cbd5e1;font-size:16px;"><td style="padding-top:10px;"><strong>TOTAL PAID</strong></td><td style="padding-top:10px;"><strong>%s</strong></td></tr>
		 </table></div>`,
		html.EscapeString(b.HostName), html.EscapeString(b.HostPhone),
		html.EscapeString(kidLine),
		html.EscapeString(b.PartyDate), html.EscapeString(b.StartTime), html.EscapeString(b.EndTime),
		html.EscapeString(strings.ReplaceAll(b.ZoneAccess, "_", " ")), b.GuestsCount,
		foodHTML, html.EscapeString(pmLabel), cashHTML, html.EscapeString(fmtMoneyCents(st, b.TotalCents)),
	)
	textBody := tHead + fmt.Sprintf(
		"Host: %s (%s)\nBirthday Star: %s\nDate & Time: %s (%s-%s)\nFacilities: %s (%d guests)\n%sMode of Payment: %s\n%sTOTAL PAID: %s\n",
		b.HostName, b.HostPhone, kidLine, b.PartyDate, b.StartTime, b.EndTime, b.ZoneAccess, b.GuestsCount,
		foodText, pmLabel, cashText, fmtMoneyCents(st, b.TotalCents),
	)
	subject := fmt.Sprintf("[%s] Birthday Party Confirmed — %s (%s)", arenaName, b.BookingNumber, b.PartyDate)
	return s.sendCustomerHTML(ctx, b.HostEmail, subject, htmlBody, textBody, strict)
}
