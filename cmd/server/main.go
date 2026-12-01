package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"playarena/internal/api"
	"playarena/internal/store"
	"playarena/migrations"
	"playarena/web"
)

func main() {
	desktopMode := flag.Bool("desktop", false, "Launch standalone Desktop App window (Edge/Chrome --app mode)")
	addrFlag := flag.String("addr", envOrDefault("PLAYARENA_ADDR", ":8080"), "HTTP listen address")
	dsnFlag := flag.String("dsn", os.Getenv("PLAYARENA_DSN"), "Database file path or DSN")
	flag.Parse()

	dsn := resolveDefaultDSN(*dsnFlag)
	if dir := filepath.Dir(dsn); dir != "" && dir != "." {
		_ = os.MkdirAll(dir, 0755)
		if lf, err := os.OpenFile(filepath.Join(dir, "playarena.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644); err == nil {
			defer lf.Close()
			log.SetOutput(io.MultiWriter(os.Stdout, lf))
		}
	}

	port := extractPort(*addrFlag)
	localURL := "http://localhost:" + port

	ln, err := net.Listen("tcp", *addrFlag)
	if err != nil {
		if *desktopMode && isExistingServerHealthy("http://127.0.0.1:"+port+"/api/v1/health") {
			log.Printf("PlayArena already running on %s — opening desktop window", localURL)
			launchDesktopWindow(localURL)
			return
		}
		log.Fatalf("failed to listen on %s: %v", *addrFlag, err)
	}

	dbDriver := envOrDefault("PLAYARENA_DB_DRIVER", "sqlite")
	if dbDriver != "sqlite" {
		log.Fatalf("driver %q selected: use migrations/postgres/001_init.sql and wire pgx/lib/pq store implementation for cloud Postgres", dbDriver)
	}

	jwtSecret := envOrDefault("PLAYARENA_JWT_SECRET", "playarena-local-dev-secret-change-in-cloud")

	st, err := store.NewSQLiteStore(dsn, migrations.SQLiteInitSQL)
	if err != nil {
		log.Fatalf("failed to open database: %v", err)
	}
	defer st.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := st.Migrate(ctx); err != nil {
		log.Fatalf("database migration failed: %v", err)
	}
	if err := st.SeedDefaults(ctx); err != nil {
		log.Fatalf("seed defaults failed: %v", err)
	}

	srv := api.NewServer(st, jwtSecret, dbDriver, web.Assets())
	workerCtx, workerCancel := context.WithCancel(context.Background())
	defer workerCancel()
	srv.StartMaintenanceWorkers(workerCtx)

	log.Printf("PlayArena server running on %s (DB: %s -> %s)", localURL, dbDriver, dsn)
	for _, ip := range lanIPs() {
		log.Printf("  Mobile / LAN Access: http://%s:%s/mobile  |  Scanner: http://%s:%s/scanner", ip, port, ip, port)
	}

	if *desktopMode {
		go launchDesktopWindow(localURL)
	}

	httpServer := &http.Server{
		Handler:      srv,
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 30 * time.Second,
	}
	if err := httpServer.Serve(ln); err != nil && err != http.ErrServerClosed {
		log.Fatalf("server error: %v", err)
	}
}

func envOrDefault(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func resolveDefaultDSN(explicit string) string {
	if s := strings.TrimSpace(explicit); s != "" {
		return s
	}
	// Preserve portable/dev mode if playarena.db exists in current working directory
	if _, err := os.Stat("playarena.db"); err == nil {
		return "playarena.db"
	}
	// Installed Windows app stores writable database safely inside %LocalAppData%\PlayArena\playarena.db
	if localApp := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); localApp != "" {
		return filepath.Join(localApp, "PlayArena", "playarena.db")
	}
	if cfgDir, err := os.UserConfigDir(); err == nil && cfgDir != "" {
		return filepath.Join(cfgDir, "PlayArena", "playarena.db")
	}
	return "playarena.db"
}

func isExistingServerHealthy(url string) bool {
	client := &http.Client{Timeout: 800 * time.Millisecond}
	resp, err := client.Get(url)
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

func extractPort(addr string) string {
	if idx := strings.LastIndex(addr, ":"); idx >= 0 && idx+1 < len(addr) {
		return addr[idx+1:]
	}
	return "8080"
}

func lanIPs() []string {
	var ips []string
	ifaces, err := net.Interfaces()
	if err != nil {
		return ips
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := iface.Addrs()
		for _, a := range addrs {
			var ip net.IP
			switch v := a.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			if ip != nil && ip.To4() != nil {
				ips = append(ips, ip.String())
			}
		}
	}
	return ips
}

func launchDesktopWindow(targetURL string) {
	time.Sleep(400 * time.Millisecond)
	if runtime.GOOS == "windows" {
		candidates := []string{
			`C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe`,
			`C:\Program Files\Microsoft\Edge\Application\msedge.exe`,
			`C:\Program Files\Google\Chrome\Application\chrome.exe`,
			`C:\Program Files (x86)\Google\Chrome\Application\chrome.exe`,
		}
		dataDir := filepath.Join(os.TempDir(), "playarena-desktop-profile")
		for _, bin := range candidates {
			if _, err := os.Stat(bin); err == nil {
				cmd := exec.Command(bin, fmt.Sprintf("--app=%s", targetURL), "--user-data-dir="+dataDir)
				if err := cmd.Start(); err == nil {
					return
				}
			}
		}
		_ = exec.Command("rundll32", "url.dll,FileProtocolHandler", targetURL).Start()
	}
}
