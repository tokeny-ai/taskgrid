package focus

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/hex"
	"io"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"taskgrid/internal/platform/config"
	"taskgrid/internal/platform/crypto"
	"taskgrid/internal/platform/db"
	"taskgrid/internal/platform/hlc"
	"taskgrid/internal/platform/reqctx"
	"taskgrid/internal/service/auth"
	"taskgrid/internal/service/collab"
	"taskgrid/internal/service/governance"
	"taskgrid/internal/service/task"
)

// extractPDFDecodedText decodes the embedded /ToUnicode CMap and page stream hex strings
// from our pure-Go subsetted PDF so tests can assert exact visible text!
func extractPDFDecodedText(t *testing.T, pdfBytes []byte) string {
	t.Helper()
	// Decompress all FlateDecode streams
	reStream := regexp.MustCompile(`(?s)stream\r?\n(.*?)\r?\nendstream`)
	matches := reStream.FindAllSubmatch(pdfBytes, -1)
	var allStreams []string
	for _, m := range matches {
		raw := m[1]
		if zr, err := zlib.NewReader(bytes.NewReader(raw)); err == nil {
			if dec, rerr := io.ReadAll(zr); rerr == nil {
				allStreams = append(allStreams, string(dec))
			}
			_ = zr.Close()
		} else {
			allStreams = append(allStreams, string(raw))
		}
	}

	// Build glyphID -> rune map from CMap blocks (both Regular and Bold)
	reBF := regexp.MustCompile(`<([0-9A-Fa-f]{4})>\s+<([0-9A-Fa-f]{4,8})>`)
	// Track font-specific CMaps by order: F1 (regular), F2 (bold)
	var cmaps []map[string]rune
	for _, s := range allStreams {
		if !strings.Contains(s, "beginbfchar") {
			continue
		}
		m := map[string]rune{}
		for _, pair := range reBF.FindAllStringSubmatch(s, -1) {
			gid := strings.ToUpper(pair[1])
			uHex := pair[2]
			ub, err := hex.DecodeString(uHex)
			if err != nil || len(ub) < 2 {
				continue
			}
			u16 := make([]uint16, len(ub)/2)
			for i := 0; i < len(u16); i++ {
				u16[i] = uint16(ub[2*i])<<8 | uint16(ub[2*i+1])
			}
			rs := utf16.Decode(u16)
			if len(rs) > 0 {
				m[gid] = rs[0]
			}
		}
		cmaps = append(cmaps, m)
	}

	// Find content stream (contains "BT") and decode `<HEX> Tj` using active font (/F1 or /F2)
	var sb strings.Builder
	reToken := regexp.MustCompile(`/F([12])\s+[0-9.]+\s+Tf|<([0-9A-Fa-f]+)>\s*Tj`)
	for _, s := range allStreams {
		if !strings.Contains(s, " Tj") {
			continue
		}
		curFont := 0
		for _, tok := range reToken.FindAllStringSubmatch(s, -1) {
			if tok[1] != "" {
				if tok[1] == "2" && len(cmaps) > 1 {
					curFont = 1
				} else {
					curFont = 0
				}
				continue
			}
			if tok[2] != "" && curFont < len(cmaps) {
				hx := strings.ToUpper(tok[2])
				for i := 0; i+4 <= len(hx); i += 4 {
					if r, ok := cmaps[curFont][hx[i:i+4]]; ok {
						sb.WriteRune(r)
					}
				}
				sb.WriteByte('\n')
			}
		}
	}
	return sb.String()
}

func TestExportDailyPlannerPDFFiltersTodayAndRendersChecklists(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Config{
		Mode:         config.ModeStandalone,
		DBDriver:     "sqlite",
		DBDSN:        filepath.Join(dir, "pdf_daily.db"),
		PublicOrigin: "http://127.0.0.1:8096",
		MasterKey:    []byte("0123456789abcdef0123456789abcdef"),
		DemoSeed:     false,
	}
	database, err := db.Open(cfg.DBDriver, cfg.DBDSN)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer database.Close()
	if err := database.MigrateUp(context.Background()); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	kr, _ := crypto.NewKeyRing(cfg.MasterKey)
	clk := hlc.NewClock(nil)
	gov := governance.NewService(database, kr, nil)
	hub := collab.NewHub(nil)
	authSvc := auth.NewService(cfg, database, kr, gov, gov, hub)
	taskSvc := task.NewService(database, clk, gov, gov, hub)
	focusSvc := NewService(database, clk, authSvc, gov, gov, hub, taskSvc, cfg.PublicOrigin)
	authSvc.SetWorkspaceInitializer(func(txCtx context.Context, tenantID, workspaceID, ownerUserID, kind string, nowMs int64) error {
		return taskSvc.InitializeWorkspaceAnchorsTx(txCtx, tenantID, workspaceID, ownerUserID, kind, nowMs, false)
	})
	if err := authSvc.EnsureStandaloneDemoGuest(context.Background()); err != nil {
		t.Fatalf("seed guest: %v", err)
	}

	ctx := context.Background()
	rc := reqctx.RequestContext{
		TenantID:          db.SystemGuestTenantID,
		WorkspaceID:       db.SystemGuestWorkspaceID,
		ActorID:           db.SystemGuestUserID,
		PrincipalType:     reqctx.PrincipalUserSession,
		Role:              "owner",
		AllowedScopes:     []string{"task:read", "task:write"},
		AllowPrivateVault: true,
	}

	cst := time.FixedZone("CST", 8*3600)
	due16 := time.Date(2026, 12, 16, 18, 0, 0, 0, cst).UnixMilli()

	// 1. Today's task (2026-12-14) with 3 checklists (2nd checked)
	todayTask, err := taskSvc.CreateTask(ctx, rc, task.CreateTaskInput{
		Title: "今日核心发布任务", Visibility: "private", Priority: "p0", EstimateMin: 45, PlanDayYMD: 20261214,
	})
	if err != nil {
		t.Fatalf("create today task: %v", err)
	}
	if _, _, err := taskSvc.AddChecklist(ctx, rc, todayTask.ID, "核对数据库迁移脚本", 15); err != nil {
		t.Fatalf("add checklist 1: %v", err)
	}
	ck2, _, err := taskSvc.AddChecklist(ctx, rc, todayTask.ID, "验证生产健康检查", 15)
	if err != nil {
		t.Fatalf("add checklist 2: %v", err)
	}
	if _, _, _, err := taskSvc.ToggleChecklist(ctx, rc, todayTask.ID, ck2.ID, true); err != nil {
		t.Fatalf("toggle checklist 2: %v", err)
	}
	if _, _, err := taskSvc.AddChecklist(ctx, rc, todayTask.ID, "通知客户上线结果", 15); err != nil {
		t.Fatalf("add checklist 3: %v", err)
	}

	// 2. Overdue unfinished task (2026-12-13) -> MUST appear in today's planner
	if _, err := taskSvc.CreateTask(ctx, rc, task.CreateTaskInput{
		Title: "昨日逾期跟进事项", Visibility: "private", Priority: "p1", EstimateMin: 30, PlanDayYMD: 20261213,
	}); err != nil {
		t.Fatalf("create overdue task: %v", err)
	}

	// 3. Future tasks (2026-12-15 & 2026-12-16) -> MUST NOT appear in 2026-12-14 daily planner!
	if _, err := taskSvc.CreateTask(ctx, rc, task.CreateTaskInput{
		Title: "明天重要会议筹备", Visibility: "private", Priority: "p1", EstimateMin: 30, PlanDayYMD: 20261215,
	}); err != nil {
		t.Fatalf("create tomorrow task: %v", err)
	}
	if _, err := taskSvc.CreateTask(ctx, rc, task.CreateTaskInput{
		Title: "后天工作季度复盘", Visibility: "private", Priority: "p1", EstimateMin: 30, DueAtMs: &due16,
	}); err != nil {
		t.Fatalf("create future due task: %v", err)
	}

	pdfBytes, err := focusSvc.ExportDailyPlannerPDF(ctx, rc, 20261214)
	if err != nil {
		t.Fatalf("ExportDailyPlannerPDF: %v", err)
	}
	if !bytes.HasPrefix(pdfBytes, []byte("%PDF-1.4")) {
		t.Fatalf("invalid PDF header")
	}

	decoded := extractPDFDecodedText(t, pdfBytes)
	for _, must := range []string{"今日核心发布任务", "核对数据库迁移脚本", "验证生产健康检查", "通知客户上线结果", "子步骤 1/3", "昨日逾期跟进事项"} {
		if !strings.Contains(decoded, must) {
			t.Fatalf("expected %q in daily PDF text, got:\n%s", must, decoded)
		}
	}
	for _, forbid := range []string{"明天重要会议筹备", "后天工作季度复盘"} {
		if strings.Contains(decoded, forbid) {
			t.Fatalf("future task %q leaked into 2026-12-14 daily PDF! text:\n%s", forbid, decoded)
		}
	}
}
