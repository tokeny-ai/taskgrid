package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"taskgrid/internal/platform/config"
	"taskgrid/internal/platform/crypto"
	"taskgrid/internal/platform/db"
	"taskgrid/internal/platform/hlc"
	"taskgrid/internal/platform/reqctx"
	"taskgrid/internal/service/auth"
	"taskgrid/internal/service/collab"
	"taskgrid/internal/service/focus"
	"taskgrid/internal/service/governance"
	"taskgrid/internal/service/task"
)

func callTaskGridMCP(t *testing.T, svc *Service, rc reqctx.RequestContext, method string, params map[string]any) (bool, map[string]any, string) {
	t.Helper()
	body, _ := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  method,
		"params":  params,
	})
	req := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	svc.HandleMCP(rec, req, rc)
	if rec.Code != http.StatusOK {
		t.Fatalf("mcp %s http status=%d body=%s", method, rec.Code, rec.Body.String())
	}
	var env struct {
		Result map[string]any `json:"result"`
		Error  map[string]any `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode rpc envelope: %v body=%s", err, rec.Body.String())
	}
	if env.Error != nil {
		t.Fatalf("rpc error: %v", env.Error)
	}
	isErr, _ := env.Result["isError"].(bool)
	if method != "tools/call" {
		return isErr, env.Result, ""
	}
	contents, _ := env.Result["content"].([]any)
	rawText := ""
	if len(contents) > 0 {
		if m, ok := contents[0].(map[string]any); ok {
			rawText, _ = m["text"].(string)
		}
	}
	var parsed map[string]any
	_ = json.Unmarshal([]byte(rawText), &parsed)
	return isErr, parsed, rawText
}

func TestExpandedMCPToolsEndToEnd(t *testing.T) {
	cfg := config.Config{
		Mode:            config.ModeStandalone,
		DBDriver:        "sqlite",
		DBDSN:           t.TempDir() + "/mcp_expand.db",
		MasterKey:       []byte("0123456789abcdef0123456789abcdef"),
		PublicOrigin:    "http://127.0.0.1:8096",
		DefaultAIModel: "deepseek-chat",
	}
	database, err := db.Open(cfg.DBDriver, cfg.DBDSN)
	if err != nil {
		t.Fatalf("db open: %v", err)
	}
	defer database.Close()
	if err := database.MigrateUp(context.Background()); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	kr, err := crypto.NewKeyRing(cfg.MasterKey)
	if err != nil {
		t.Fatalf("keyring: %v", err)
	}
	govSvc := governance.NewService(database, kr, nil)
	hub := collab.NewHub(nil)
	clk := hlc.NewClock(nil)
	authSvc := auth.NewService(cfg, database, kr, govSvc, govSvc, hub)
	taskSvc := task.NewService(database, clk, govSvc, govSvc, hub)
	focusSvc := focus.NewService(database, clk, authSvc, govSvc, govSvc, hub, taskSvc, cfg.PublicOrigin)
	authSvc.SetWorkspaceInitializer(func(txCtx context.Context, tenantID, workspaceID, ownerUserID, kind string, nowMs int64) error {
		return taskSvc.InitializeWorkspaceAnchorsTx(txCtx, tenantID, workspaceID, ownerUserID, kind, nowMs, false)
	})
	if err := authSvc.EnsureStandaloneDemoGuest(context.Background()); err != nil {
		t.Fatalf("seed guest: %v", err)
	}
	aiSvc := NewService(cfg, database, kr, authSvc, govSvc, taskSvc, focusSvc)

	rc := reqctx.RequestContext{
		TenantID:          db.SystemGuestTenantID,
		WorkspaceID:       db.SystemGuestWorkspaceID,
		ActorID:           db.SystemGuestUserID,
		PrincipalType:     reqctx.PrincipalAPIKey,
		Role:              "owner",
		AllowPrivateVault: true,
		AllowedScopes:     []string{"mcp:invoke", "task:read", "task:write", "ai:invoke"},
	}

	// 1. tools/list exposes all 17 tools
	isErr, listRes, _ := callTaskGridMCP(t, aiSvc, rc, "tools/list", nil)
	if isErr {
		t.Fatalf("tools/list failed")
	}
	toolsArr, _ := listRes["tools"].([]any)
	if len(toolsArr) != 17 {
		t.Fatalf("expected 17 MCP tools, got %d", len(toolsArr))
	}

	// 2. list_lists + create_list
	isErr, listsOut, raw := callTaskGridMCP(t, aiSvc, rc, "tools/call", map[string]any{"name": "list_lists", "arguments": map[string]any{}})
	if isErr || listsOut["lists"] == nil {
		t.Fatalf("list_lists failed: %s", raw)
	}
	isErr, createdList, raw := callTaskGridMCP(t, aiSvc, rc, "tools/call", map[string]any{
		"name":      "create_list",
		"arguments": map[string]any{"name": "MCP 扩展测试清单", "colorHex": "#10b981"},
	})
	if isErr || createdList["id"] == nil {
		t.Fatalf("create_list failed: %s", raw)
	}
	listID, _ := createdList["id"].(string)

	// 3. quick_create_task -> manage_checklist (add/list/toggle/delete) -> delete_task
	isErr, createdTask, raw := callTaskGridMCP(t, aiSvc, rc, "tools/call", map[string]any{
		"name": "quick_create_task",
		"arguments": map[string]any{
			"title":       "MCP 端到端闭环验证任务",
			"priority":    "p1",
			"planDay":     "today",
			"estimateMin": 30,
			"listId":      listID,
		},
	})
	if isErr || createdTask["id"] == nil {
		t.Fatalf("quick_create_task failed: %s", raw)
	}
	taskID, _ := createdTask["id"].(string)

	isErr, addChk, raw := callTaskGridMCP(t, aiSvc, rc, "tools/call", map[string]any{
		"name":      "manage_checklist",
		"arguments": map[string]any{"taskId": taskID, "action": "add", "title": "步骤 1：写单测", "estimateMin": 15},
	})
	if isErr {
		t.Fatalf("manage_checklist add failed: %s", raw)
	}
	itemObj, _ := addChk["item"].(map[string]any)
	itemID, _ := itemObj["id"].(string)
	if itemID == "" {
		t.Fatalf("missing checklist item id: %s", raw)
	}

	isErr, togChk, raw := callTaskGridMCP(t, aiSvc, rc, "tools/call", map[string]any{
		"name":      "manage_checklist",
		"arguments": map[string]any{"taskId": taskID, "action": "toggle", "itemId": itemID, "checked": true},
	})
	if isErr || togChk["progressPct"] != float64(99) {
		t.Fatalf("manage_checklist toggle failed: %s", raw)
	}

	isErr, listChk, raw := callTaskGridMCP(t, aiSvc, rc, "tools/call", map[string]any{
		"name":      "manage_checklist",
		"arguments": map[string]any{"taskId": taskID, "action": "list"},
	})
	if isErr || listChk["progressPct"] != float64(99) {
		t.Fatalf("manage_checklist list failed: %s", raw)
	}

	isErr, delChk, raw := callTaskGridMCP(t, aiSvc, rc, "tools/call", map[string]any{
		"name":      "manage_checklist",
		"arguments": map[string]any{"taskId": taskID, "action": "delete", "itemId": itemID},
	})
	if isErr || delChk["deleted"] != true {
		t.Fatalf("manage_checklist delete failed: %s", raw)
	}

	// 4. create_timeblock -> update_or_delete_timeblock (update -> delete) -> apply_auto_timebox
	isErr, tbOut, raw := callTaskGridMCP(t, aiSvc, rc, "tools/call", map[string]any{
		"name": "create_timeblock",
		"arguments": map[string]any{
			"title":     "MCP 专注块",
			"day":       "today",
			"startTime": "09:30",
			"endTime":   "10:15",
			"taskId":    taskID,
		},
	})
	if isErr {
		t.Fatalf("create_timeblock failed: %s", raw)
	}
	tbObj, _ := tbOut["timeblock"].(map[string]any)
	blockID, _ := tbObj["id"].(string)
	if blockID == "" {
		t.Fatalf("missing timeblock id: %s", raw)
	}

	isErr, tbPatch, raw := callTaskGridMCP(t, aiSvc, rc, "tools/call", map[string]any{
		"name": "update_or_delete_timeblock",
		"arguments": map[string]any{
			"blockId":   blockID,
			"action":    "update",
			"startTime": "10:00",
			"endTime":   "10:45",
			"isLocked":  true,
			"title":     "MCP 已锁定专注块",
		},
	})
	if isErr || tbPatch["startTime"] != "10:00" {
		t.Fatalf("update_or_delete_timeblock update failed: %s", raw)
	}

	isErr, tbDel, raw := callTaskGridMCP(t, aiSvc, rc, "tools/call", map[string]any{
		"name":      "update_or_delete_timeblock",
		"arguments": map[string]any{"blockId": blockID, "action": "delete"},
	})
	if isErr || tbDel["deleted"] != true {
		t.Fatalf("update_or_delete_timeblock delete failed: %s", raw)
	}

	isErr, applyOut, raw := callTaskGridMCP(t, aiSvc, rc, "tools/call", map[string]any{
		"name":      "apply_auto_timebox",
		"arguments": map[string]any{"day": "today", "horizonDays": 1},
	})
	if isErr || applyOut["applied"] != true {
		t.Fatalf("apply_auto_timebox failed: %s", raw)
	}

	// 5. create_habit -> checkin_habit -> list_habits
	isErr, habitOut, raw := callTaskGridMCP(t, aiSvc, rc, "tools/call", map[string]any{
		"name":      "create_habit",
		"arguments": map[string]any{"title": "每日复盘", "goalPerDay": 1, "unitLabel": "次"},
	})
	if isErr || habitOut["id"] == nil {
		t.Fatalf("create_habit failed: %s", raw)
	}
	habitID, _ := habitOut["id"].(string)

	isErr, checkinOut, raw := callTaskGridMCP(t, aiSvc, rc, "tools/call", map[string]any{
		"name":      "checkin_habit",
		"arguments": map[string]any{"habitId": habitID, "day": time.Now().In(cstLocation()).Format("2006-01-02")},
	})
	if isErr || checkinOut["doneCount"] != float64(1) {
		t.Fatalf("checkin_habit failed: %s", raw)
	}

	isErr, habitsList, raw := callTaskGridMCP(t, aiSvc, rc, "tools/call", map[string]any{
		"name":      "list_habits",
		"arguments": map[string]any{},
	})
	if isErr || habitsList["total"] != float64(1) {
		t.Fatalf("list_habits failed: %s", raw)
	}

	// 6. manage_notes (create -> list -> update -> delete)
	isErr, noteCreate, raw := callTaskGridMCP(t, aiSvc, rc, "tools/call", map[string]any{
		"name":      "manage_notes",
		"arguments": map[string]any{"action": "create", "title": "架构灵感", "content": "15 分钟时间块 + OAuth 2.1", "colorKey": "mint"},
	})
	if isErr {
		t.Fatalf("manage_notes create failed: %s", raw)
	}
	noteObj, _ := noteCreate["note"].(map[string]any)
	noteID, _ := noteObj["id"].(string)

	isErr, noteList, raw := callTaskGridMCP(t, aiSvc, rc, "tools/call", map[string]any{
		"name":      "manage_notes",
		"arguments": map[string]any{"action": "list"},
	})
	if isErr || noteList["total"] != float64(1) {
		t.Fatalf("manage_notes list failed: %s", raw)
	}

	isErr, noteUpd, raw := callTaskGridMCP(t, aiSvc, rc, "tools/call", map[string]any{
		"name":      "manage_notes",
		"arguments": map[string]any{"action": "update", "noteId": noteID, "content": "已更新随手贴", "pinned": true},
	})
	if isErr || noteUpd["action"] != "update" {
		t.Fatalf("manage_notes update failed: %s", raw)
	}

	isErr, noteDel, raw := callTaskGridMCP(t, aiSvc, rc, "tools/call", map[string]any{
		"name":      "manage_notes",
		"arguments": map[string]any{"action": "delete", "noteId": noteID},
	})
	if isErr || noteDel["deleted"] != true {
		t.Fatalf("manage_notes delete failed: %s", raw)
	}

	// 7. get_focus_summary
	isErr, focusSum, raw := callTaskGridMCP(t, aiSvc, rc, "tools/call", map[string]any{
		"name":      "get_focus_summary",
		"arguments": map[string]any{},
	})
	if isErr || focusSum == nil {
		t.Fatalf("get_focus_summary failed: %s", raw)
	}

	// 8. delete_task cleanup
	isErr, delTask, raw := callTaskGridMCP(t, aiSvc, rc, "tools/call", map[string]any{
		"name":      "delete_task",
		"arguments": map[string]any{"taskId": taskID},
	})
	if isErr || delTask["deleted"] != true {
		t.Fatalf("delete_task failed: %s", raw)
	}

	// 9. Security check: AllowPrivateVault=false cannot access habits or create private lists
	noPrivRC := rc
	noPrivRC.AllowPrivateVault = false
	isErr, _, _ = callTaskGridMCP(t, aiSvc, noPrivRC, "tools/call", map[string]any{"name": "create_habit", "arguments": map[string]any{"title": "Forbidden"}})
	if !isErr {
		t.Fatalf("expected create_habit rejected when AllowPrivateVault=false")
	}
}
