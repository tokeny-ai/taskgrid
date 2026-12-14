package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"taskgrid/cmd/taskgrid/webui"
	"taskgrid/internal/platform/config"
	"taskgrid/internal/platform/crypto"
	"taskgrid/internal/platform/db"
	"taskgrid/internal/platform/hlc"
	"taskgrid/internal/service/ai"
	"taskgrid/internal/service/auth"
	"taskgrid/internal/service/bridge"
	"taskgrid/internal/service/collab"
	"taskgrid/internal/service/focus"
	"taskgrid/internal/service/governance"
	"taskgrid/internal/service/task"
	"taskgrid/internal/transport/httpserver"
)

func main() {
	healthcheck := flag.Bool("healthcheck", false, "probe local /healthz and exit 0/1 for container healthchecks")
	migrateOnly := flag.Bool("migrate", false, "run database migrations + builtin template seed and exit")
	flag.Parse()

	cfg := config.LoadFromEnv()
	if *healthcheck {
		os.Exit(runHealthcheck(cfg.Addr))
	}
	if err := cfg.Validate(); err != nil {
		log.Fatalf("[taskgrid] invalid configuration: %v", err)
	}

	masterKey := cfg.MasterKey
	if len(masterKey) < crypto.MinMasterKeyBytes {
		// In standalone mode, auto-persist a local random 32-byte master key in DataDir/.master.key
		masterKey = loadOrCreateLocalMasterKey(cfg.DataDir)
	}
	keyRing, err := crypto.NewKeyRing(masterKey)
	if err != nil {
		log.Fatalf("[taskgrid] init keyring: %v", err)
	}

	database, err := db.Open(cfg.DBDriver, cfg.DBDSN)
	if err != nil {
		log.Fatalf("[taskgrid] open db (%s): %v", cfg.DBDriver, err)
	}
	defer database.Close()

	ctx := context.Background()
	skipEnv := strings.TrimSpace(os.Getenv("TKG_SKIP_MIGRATE"))
	skipMigrate := strings.EqualFold(skipEnv, "true") || skipEnv == "1"
	if *migrateOnly || !skipMigrate {
		if err := database.MigrateUp(ctx); err != nil {
			log.Fatalf("[taskgrid] migrate db: %v", err)
		}
	} else {
		if err := database.Ping(ctx); err != nil {
			log.Fatalf("[taskgrid] db ping failed: %v", err)
		}
	}

	clk := hlc.NewClock(nil)
	govSvc := governance.NewService(database, keyRing, nil)
	hub := collab.NewHub(func(delta int64) {
		govSvc.Metrics().WSActiveConnections.Add(delta)
	})
	authSvc := auth.NewService(cfg, database, keyRing, govSvc, govSvc, hub)
	taskSvc := task.NewService(database, clk, govSvc, govSvc, hub)
	focusSvc := focus.NewService(database, clk, authSvc, govSvc, govSvc, hub, taskSvc, cfg.PublicOrigin)
	bridgeSvc := bridge.NewService(cfg, database, keyRing, authSvc, govSvc, govSvc, hub, taskSvc)
	aiSvc := ai.NewService(cfg, database, keyRing, authSvc, govSvc, taskSvc, focusSvc)

	taskSvc.SetPhaseGridBridge(bridgeSvc)
	focusSvc.SetPhaseGridBridge(bridgeSvc)
	authSvc.SetWorkspaceInitializer(func(txCtx context.Context, tenantID, workspaceID, ownerUserID, kind string, nowMs int64) error {
		return taskSvc.InitializeWorkspaceAnchorsTx(txCtx, tenantID, workspaceID, ownerUserID, kind, nowMs, cfg.DemoSeed && (workspaceID == db.SystemGuestWorkspaceID || workspaceID == db.SystemGuestTeamWorkspaceID))
	})

	if *migrateOnly {
		if err := taskSvc.SeedBuiltinTemplates(ctx); err != nil {
			log.Fatalf("[taskgrid] seed builtin templates: %v", err)
		}
		log.Printf("[taskgrid] migration and template seed complete")
		return
	}

	if cfg.Mode == config.ModeStandalone && !cfg.SSOEnabled {
		if err := authSvc.EnsureStandaloneDemoGuest(ctx); err != nil {
			log.Fatalf("[taskgrid] ensure demo workspace: %v", err)
		}
	}
	if !skipMigrate {
		if err := taskSvc.SeedBuiltinTemplates(ctx); err != nil {
			log.Fatalf("[taskgrid] seed 16 builtin SOP templates: %v", err)
		}
	}

	srv := httpserver.New(cfg, database, authSvc, taskSvc, focusSvc, bridgeSvc, aiSvc, govSvc, hub, webui.DistFS())
	httpSrv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	go func() {
		log.Printf("[taskgrid] ready on http://%s (mode=%s, db=%s, sso=%v)", cfg.Addr, cfg.Mode, cfg.DBDriver, cfg.SSOEnabled)
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("[taskgrid] http server error: %v", err)
		}
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	<-sigCh
	shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(shutCtx)
	srv.Close(shutCtx)
	log.Printf("[taskgrid] shutdown complete")
}

func runHealthcheck(addr string) int {
	_, port, err := net.SplitHostPort(addr)
	if err != nil || port == "" {
		port = "8096"
	}
	c := &http.Client{Timeout: 2 * time.Second}
	resp, err := c.Get("http://127.0.0.1:" + port + "/readyz")
	if err != nil {
		return 1
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		return 0
	}
	return 1
}

func loadOrCreateLocalMasterKey(dataDir string) []byte {
	_ = os.MkdirAll(dataDir, 0o755)
	p := filepath.Join(dataDir, ".master.key")
	if b, err := os.ReadFile(p); err == nil {
		if dec, err := hex.DecodeString(string(b)); err == nil && len(dec) >= 32 {
			return dec
		}
	}
	buf := make([]byte, 32)
	_, _ = rand.Read(buf)
	_ = os.WriteFile(p, []byte(hex.EncodeToString(buf)), 0o600)
	fmt.Printf("[taskgrid] generated local master key at %s\n", p)
	return buf
}
