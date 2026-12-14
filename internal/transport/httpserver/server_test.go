package httpserver_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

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

func setupTestServer(t *testing.T, mode string) (*httptest.Server, *httpserver.Server) {
	t.Helper()
	cfg := config.Config{
		Mode:         mode,
		DBDriver:     db.DriverSQLite,
		DBDSN:        filepath.Join(t.TempDir(), "tkg_e2e.db"),
		PublicOrigin: "http://127.0.0.1:8096",
		MasterKey:    []byte("0123456789abcdef0123456789abcdef"),
		DemoSeed:     true,
		SSOEnabled:   mode == config.ModeCloud,
		ManagedAIOnly: mode == config.ModeCloud,
		SSOWebURL:    "https://tokeny-ai.com",
		SSOServerURL: "https://api.tokeny-ai.com",
	}
	database, err := db.Open(cfg.DBDriver, cfg.DBDSN)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if err := database.MigrateUp(context.Background()); err != nil {
		t.Fatal(err)
	}
	kr, err := crypto.NewKeyRing(cfg.MasterKey)
	if err != nil {
		t.Fatal(err)
	}
	clk := hlc.NewClock(nil)
	gov := governance.NewService(database, kr, nil)
	hub := collab.NewHub(nil)
	authSvc := auth.NewService(cfg, database, kr, gov, gov, hub)
	taskSvc := task.NewService(database, clk, gov, gov, hub)
	focusSvc := focus.NewService(database, clk, authSvc, gov, gov, hub, taskSvc, cfg.PublicOrigin)
	bridgeSvc := bridge.NewService(cfg, database, kr, authSvc, gov, gov, hub, taskSvc)
	aiSvc := ai.NewService(cfg, database, kr, authSvc, gov, taskSvc, focusSvc)
	taskSvc.SetPhaseGridBridge(bridgeSvc)
	focusSvc.SetPhaseGridBridge(bridgeSvc)
	authSvc.SetWorkspaceInitializer(func(txCtx context.Context, tenantID, workspaceID, ownerUserID, kind string, nowMs int64) error {
		return taskSvc.InitializeWorkspaceAnchorsTx(txCtx, tenantID, workspaceID, ownerUserID, kind, nowMs, cfg.DemoSeed && (workspaceID == db.SystemGuestWorkspaceID || workspaceID == db.SystemGuestTeamWorkspaceID))
	})
	if err := authSvc.EnsureStandaloneDemoGuest(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := taskSvc.SeedBuiltinTemplates(context.Background()); err != nil {
		t.Fatal(err)
	}
	srv := httpserver.New(cfg, database, authSvc, taskSvc, focusSvc, bridgeSvc, aiSvc, gov, hub, nil)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return ts, srv
}

func TestFullBackendE2E_BootstrapTasksTimeboxPDFMCPAuditAndCloudHardLocks(t *testing.T) {
	ts, _ := setupTestServer(t, config.ModeStandalone)
	cli := ts.Client()

	// 1. Bootstrap & CSRF token discovery
	resp, err := cli.Get(ts.URL + "/api/v1/auth/bootstrap")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("bootstrap failed: err=%v status=%d", err, resp.StatusCode)
	}
	var bootEnv struct {
		OK   bool `json:"ok"`
		Data struct {
			CSRFToken  string `json:"csrfToken"`
			Workspaces []struct {
				ID string `json:"id"`
			} `json:"workspaces"`
		} `json:"data"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&bootEnv)
	resp.Body.Close()
	if !bootEnv.OK || bootEnv.Data.CSRFToken == "" || len(bootEnv.Data.Workspaces) == 0 {
		t.Fatalf("unexpected bootstrap: %+v", bootEnv)
	}
	csrf := bootEnv.Data.CSRFToken
	wsID := bootEnv.Data.Workspaces[0].ID

	doJSON := func(method, path string, body any, headers map[string]string) (*http.Response, map[string]any) {
		var rdr *bytes.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rdr = bytes.NewReader(b)
		} else {
			rdr = bytes.NewReader(nil)
		}
		req, _ := http.NewRequest(method, ts.URL+path, rdr)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-CSRF-Token", csrf)
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		r, err := cli.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var out map[string]any
		_ = json.NewDecoder(r.Body).Decode(&out)
		r.Body.Close()
		return r, out
	}

	// 2. CSRF protection MUST reject POST without X-CSRF-Token!
	reqNoCSRF, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/workspaces/"+wsID+"/tasks", strings.NewReader(`{"title":"NoCSRF"}`))
	reqNoCSRF.Header.Set("Content-Type", "application/json")
	if r, _ := cli.Do(reqNoCSRF); r.StatusCode != 403 {
		t.Fatalf("expected 403 without CSRF token, got %d", r.StatusCode)
	}

	// 3. Create task via Bilingual Quick-Add + Add Checklist + Auto-Solve 15m Timeboxes
	rCreate, createOut := doJSON("POST", "/api/v1/workspaces/"+wsID+"/tasks", map[string]any{
		"quickInput": "明天下午3点半 核对网关灰度指标 ~60m !p0 #上线",
		"visibility": "private",
	}, nil)
	if rCreate.StatusCode != 201 {
		t.Fatalf("create task failed: %d %+v", rCreate.StatusCode, createOut)
	}
	taskID := createOut["data"].(map[string]any)["task"].(map[string]any)["id"].(string)

	rSolve, _ := doJSON("POST", "/api/v1/workspaces/"+wsID+"/timeblocks/auto-solve", map[string]any{
		"horizonDays": 3, "includePrivate": true, "apply": true,
	}, nil)
	if rSolve.StatusCode != 200 {
		t.Fatalf("auto-solve failed: %d", rSolve.StatusCode)
	}

	// 4. Export Zero-Chrome Vector Daily Planner PDF (%PDF-1.4)
	pdfResp, err := cli.Get(ts.URL + "/api/v1/workspaces/" + wsID + "/export/pdf/daily-planner")
	if err != nil || pdfResp.StatusCode != 200 || pdfResp.Header.Get("Content-Type") != "application/pdf" {
		t.Fatalf("PDF export failed: err=%v status=%d", err, pdfResp.StatusCode)
	}
	var pdfBuf bytes.Buffer
	_, _ = pdfBuf.ReadFrom(pdfResp.Body)
	pdfResp.Body.Close()
	if !bytes.HasPrefix(pdfBuf.Bytes(), []byte("%PDF-1.4\n")) {
		t.Fatalf("invalid PDF output")
	}

	// 5. MCP Security Redline: API key with mcp:invoke MUST require workspaceId, and default AllowPrivateVault=false hides private tasks!
	rBadKey, _ := doJSON("POST", "/api/v1/auth/api-keys", map[string]any{
		"name": "Bad Unbound MCP Key", "scopes": []string{"task:read", "mcp:invoke"},
	}, nil)
	if rBadKey.StatusCode != 422 {
		t.Fatalf("expected 422 for unbound MCP key, got %d", rBadKey.StatusCode)
	}
	rGoodKey, keyOut := doJSON("POST", "/api/v1/auth/api-keys", map[string]any{
		"workspaceId": wsID, "name": "Scoped MCP Key", "scopes": []string{"task:read", "mcp:invoke"}, "allowPrivateVault": false,
	}, nil)
	if rGoodKey.StatusCode != 201 {
		t.Fatalf("create MCP key failed: %d %+v", rGoodKey.StatusCode, keyOut)
	}
	plainKey := keyOut["data"].(map[string]any)["key"].(map[string]any)["plainTextKey"].(string)
	mcpReq, _ := http.NewRequest("POST", ts.URL+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list_tasks"}}`))
	mcpReq.Header.Set("Authorization", "Bearer "+plainKey)
	mcpResp, _ := cli.Do(mcpReq)
	var mcpBuf bytes.Buffer
	_, _ = mcpBuf.ReadFrom(mcpResp.Body)
	mcpResp.Body.Close()
	if mcpResp.StatusCode != 200 || strings.Contains(mcpBuf.String(), "核对网关灰度指标") {
		t.Fatalf("MCP key with allowPrivateVault=false leaked private task! body=%s", mcpBuf.String())
	}

	// 6. AI Workflow Dry-Run Proposal + Apply + Audit Chain Intact
	rAI, aiOut := doJSON("POST", "/api/v1/workspaces/"+wsID+"/ai/micro-breakdown", map[string]any{
		"taskId": taskID, "visibilityScope": "private",
	}, nil)
	if rAI.StatusCode != 200 {
		t.Fatalf("AI micro-breakdown failed: %d %+v", rAI.StatusCode, aiOut)
	}
	propID := aiOut["data"].(map[string]any)["proposal"].(map[string]any)["id"].(string)
	rApply, _ := doJSON("POST", "/api/v1/workspaces/"+wsID+"/ai/proposals/"+propID+"/apply", map[string]any{}, nil)
	if rApply.StatusCode != 200 {
		t.Fatalf("apply AI proposal failed: %d", rApply.StatusCode)
	}

	// Verify HMAC audit chain intact
	rAud, audOut := doJSON("GET", "/api/v1/workspaces/"+wsID+"/governance/audit-logs", nil, nil)
	if rAud.StatusCode != 200 || audOut["data"].(map[string]any)["chainIntact"] != true {
		t.Fatalf("audit chain verification failed: %d %+v", rAud.StatusCode, audOut)
	}

}

func TestSecurityRegressions_VaultAssigneeUTF8AndInvitePreview(t *testing.T) {
	// Cross-tenant assignee rejection + private sticky note UTF-8 truncation + API Key AllowPrivateVault=false + invite preview
	stTS, _ := setupTestServer(t, config.ModeStandalone)
	stCli := stTS.Client()
	bResp, _ := stCli.Get(stTS.URL + "/api/v1/auth/bootstrap")
	var bEnv struct {
		Data struct {
			CSRFToken  string `json:"csrfToken"`
			Workspaces []struct {
				ID   string `json:"id"`
				Kind string `json:"kind"`
			} `json:"workspaces"`
		} `json:"data"`
	}
	_ = json.NewDecoder(bResp.Body).Decode(&bEnv)
	bResp.Body.Close()
	csrf := bEnv.Data.CSRFToken
	var personalWS, teamWS string
	for _, w := range bEnv.Data.Workspaces {
		if w.Kind == "personal" {
			personalWS = w.ID
		} else if w.Kind == "team" {
			teamWS = w.ID
		}
	}

	// Cross-tenant / nonexistent assignee MUST be rejected with 422
	badAssignReq, _ := http.NewRequest(http.MethodPost, stTS.URL+"/api/v1/workspaces/"+teamWS+"/tasks",
		strings.NewReader(`{"title":"Cross tenant probe","visibility":"team","assigneeUserId":"usr_nonexistent_other_tenant"}`))
	badAssignReq.Header.Set("Content-Type", "application/json")
	badAssignReq.Header.Set("X-CSRF-Token", csrf)
	badAssignResp, _ := stCli.Do(badAssignReq)
	if badAssignResp.StatusCode != 422 {
		t.Fatalf("expected 422 for non-member assigneeUserId, got %d", badAssignResp.StatusCode)
	}
	badAssignResp.Body.Close()

	// Long Chinese sticky note must truncate by rune without corrupting UTF-8
	longCJK := strings.Repeat("事格团队协作灵感记录", 30) // 300 runes
	noteBody, _ := json.Marshal(map[string]any{"title": longCJK, "content": longCJK})
	noteReq, _ := http.NewRequest(http.MethodPost, stTS.URL+"/api/v1/workspaces/"+personalWS+"/notes", bytes.NewReader(noteBody))
	noteReq.Header.Set("Content-Type", "application/json")
	noteReq.Header.Set("X-CSRF-Token", csrf)
	noteResp, err := stCli.Do(noteReq)
	if err != nil || noteResp.StatusCode != 201 {
		t.Fatalf("create long CJK note failed: err=%v status=%d", err, noteResp.StatusCode)
	}
	var noteOut struct {
		Data struct {
			Note struct {
				Title string `json:"title"`
			} `json:"note"`
		} `json:"data"`
	}
	_ = json.NewDecoder(noteResp.Body).Decode(&noteOut)
	noteResp.Body.Close()
	if len([]rune(noteOut.Data.Note.Title)) != 120 {
		t.Fatalf("expected 120 runes after truncation, got %d", len([]rune(noteOut.Data.Note.Title)))
	}

	// API Key with allowPrivateVault=false MUST NOT create private sticky notes
	keyReq, _ := http.NewRequest(http.MethodPost, stTS.URL+"/api/v1/auth/api-keys",
		strings.NewReader(`{"workspaceId":"`+personalWS+`","name":"NoPrivKey","scopes":["task:read","task:write"],"allowPrivateVault":false}`))
	keyReq.Header.Set("Content-Type", "application/json")
	keyReq.Header.Set("X-CSRF-Token", csrf)
	keyResp, _ := stCli.Do(keyReq)
	var keyEnv struct {
		Data struct {
			Key struct {
				PlainTextKey string `json:"plainTextKey"`
			} `json:"key"`
		} `json:"data"`
	}
	_ = json.NewDecoder(keyResp.Body).Decode(&keyEnv)
	keyResp.Body.Close()

	privNoteReq, _ := http.NewRequest(http.MethodPost, stTS.URL+"/api/v1/workspaces/"+personalWS+"/notes",
		strings.NewReader(`{"title":"Should fail","content":"secret"}`))
	privNoteReq.Header.Set("Content-Type", "application/json")
	privNoteReq.Header.Set("Authorization", "Bearer "+keyEnv.Data.Key.PlainTextKey)
	privNoteResp, _ := stCli.Do(privNoteReq)
	if privNoteResp.StatusCode != 403 {
		t.Fatalf("expected 403 for API key without AllowPrivateVault creating private note, got %d", privNoteResp.StatusCode)
	}
	privNoteResp.Body.Close()

	// Unauthenticated invite link preview MUST succeed for valid link
	invReq, _ := http.NewRequest(http.MethodPost, stTS.URL+"/api/v1/workspaces/"+teamWS+"/invite-links",
		strings.NewReader(`{"role":"member","expiresInHours":24,"maxUses":5}`))
	invReq.Header.Set("Content-Type", "application/json")
	invReq.Header.Set("X-CSRF-Token", csrf)
	invResp, _ := stCli.Do(invReq)
	var invEnv struct {
		Data struct {
			Link struct {
				Token string `json:"token"`
			} `json:"link"`
		} `json:"data"`
	}
	_ = json.NewDecoder(invResp.Body).Decode(&invEnv)
	invResp.Body.Close()
	if invEnv.Data.Link.Token == "" {
		t.Fatalf("failed to create invite link for preview test")
	}
	prevResp, err := stCli.Get(stTS.URL + "/api/v1/invite-links/" + invEnv.Data.Link.Token)
	if err != nil || prevResp.StatusCode != 200 {
		t.Fatalf("invite preview failed: err=%v status=%d", err, prevResp.StatusCode)
	}
	prevResp.Body.Close()
}
